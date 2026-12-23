// Package telemetry ingests OpenTelemetry Service Graph, Jaeger/Tempo, and
// Cilium Hubble runtime topology snapshots as normalized runtime-observation
// evidence edges so multi-repo HTTP/gRPC/TLS/DB communication can be checked
// against CALM intent (Stage 4.3 CATMA pattern).
package telemetry

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/inclaro/concordia/internal/digest"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/workspace"
)

const (
	labelRuntimeService = "Service"
	propProtocol        = "protocol"
	propTLS             = "tls"
	propPort            = "port"
	propCallCount       = "callCount"
)

// TopologySnapshot is the canonical JSON schema for exported service-graph / Hubble / Tempo edges.
type TopologySnapshot struct {
	Edges []RuntimeEdge `json:"edges"`
}

// RuntimeEdge describes one observed runtime service-to-service or service-to-datastore edge.
type RuntimeEdge struct {
	TLS       *bool  `json:"tls,omitempty"`
	Source    string `json:"source"`
	Target    string `json:"target"`
	Protocol  string `json:"protocol,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Port      int    `json:"port,omitempty"`
	CallCount int    `json:"callCount,omitempty"`
}

// IngestFile reads a runtime topology JSON file and converts it into normalized
// runtime-observation ObservedNodes and EvidenceEdges.
func IngestFile(root string, cfg *workspace.AssuranceTelemetry) (*observation.EvidenceQueryResult, error) {
	fullPath := filepath.Join(root, filepath.FromSlash(cfg.File))

	data, err := os.ReadFile(filepath.Clean(fullPath))
	if err != nil {
		return nil, fmt.Errorf("read telemetry %s: %w", cfg.File, err)
	}

	return IngestBytes(data, cfg)
}

type topologyBuilder struct {
	cfg    *workspace.AssuranceTelemetry
	result *observation.EvidenceQueryResult
}

// IngestBytes parses exported OpenTelemetry Service Graph / Hubble / Tempo JSON bytes
// into runtime-observation nodes and edges.
func IngestBytes(data []byte, cfg *workspace.AssuranceTelemetry) (*observation.EvidenceQueryResult, error) {
	var snap TopologySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return nil, fmt.Errorf("parse telemetry %s: %w", cfg.File, err)
	}

	builder := &topologyBuilder{
		cfg: cfg,
		result: &observation.EvidenceQueryResult{
			Nodes: map[string]observation.ObservedNode{},
			Edges: make([]*observation.EvidenceEdge, 0, len(snap.Edges)),
		},
	}

	for i := range snap.Edges {
		builder.addEdge(&snap.Edges[i])
	}

	observation.SortEdges(builder.result.Edges, builder.result.Nodes)

	return builder.result, nil
}

func (builder *topologyBuilder) ensureService(name string) string {
	obsID := "otel:" + builder.cfg.Environment + ":" + name
	if _, exists := builder.result.Nodes[obsID]; !exists {
		builder.result.Nodes[obsID] = observation.ObservedNode{
			ObservedID:    obsID,
			Label:         labelRuntimeService,
			QualifiedName: name,
			Environment:   builder.cfg.Environment,
			Properties:    map[string]string{"service.name": name},
		}
	}

	return obsID
}

func (builder *topologyBuilder) addEdge(edge *RuntimeEdge) {
	src := strings.TrimSpace(edge.Source)
	dst := strings.TrimSpace(edge.Target)

	if src == "" || dst == "" {
		return
	}

	fromID := builder.ensureService(src)
	toID := builder.ensureService(dst)
	kind := canonicalRuntimeKind(edge)
	props := runtimeEdgeProperties(edge)
	edgeID := "otel-edge:" + digest.SHA256HexString(builder.cfg.ID + "\x1f" + fromID + "\x1f" + toID + "\x1f" + string(kind) + "\x1f" + props[propProtocol])[:16]

	builder.result.Edges = append(builder.result.Edges, &observation.EvidenceEdge{
		ID:               edgeID,
		From:             fromID,
		To:               toID,
		Kind:             kind,
		NativeKind:       "OTEL_" + strings.ToUpper(string(kind)),
		Confidence:       observation.ConfidenceResolved,
		Role:             observation.RoleRuntimeObservation,
		Resolution:       observation.ResolutionExact,
		ResolutionMethod: "telemetry:" + builder.cfg.Format,
		Environment:      builder.cfg.Environment,
		Properties:       props,
	})
}

func runtimeEdgeProperties(edge *RuntimeEdge) map[string]string {
	props := map[string]string{}
	if edge.Protocol != "" {
		props[propProtocol] = strings.ToLower(edge.Protocol)
	}

	if edge.TLS != nil {
		props[propTLS] = strconv.FormatBool(*edge.TLS)
	} else if inferred, known := inferTLS(edge.Protocol); known {
		props[propTLS] = strconv.FormatBool(inferred)
	}

	if edge.Port > 0 {
		props[propPort] = strconv.Itoa(edge.Port)
	}

	if edge.CallCount > 0 {
		props[propCallCount] = strconv.Itoa(edge.CallCount)
	}

	return props
}

// InsecurePlaintextEdges returns runtime-observation edges explicitly observed without TLS
// (tls=false or plaintext http protocol), supporting encryption-in-transit checks (PAY-TLS-001).
func InsecurePlaintextEdges(ev *observation.EvidenceQueryResult) []*observation.EvidenceEdge {
	if ev == nil {
		return nil
	}

	var insecure []*observation.EvidenceEdge

	for _, edge := range ev.Edges {
		if edge.Role != observation.RoleRuntimeObservation {
			continue
		}

		if edge.Properties[propTLS] == "false" || edge.Properties[propProtocol] == "http" {
			insecure = append(insecure, edge)
		}
	}

	return insecure
}

func canonicalRuntimeKind(edge *RuntimeEdge) observation.CanonicalEdgeKind {
	switch strings.ToLower(strings.TrimSpace(edge.Kind)) {
	case "calls-grpc", "grpc":
		return observation.KindCallsGRPC
	case "calls-graphql", "graphql":
		return observation.KindCallsGraphQL
	case "emits-event", "event", "kafka", "pubsub":
		return observation.KindEmitsEvent
	case "reads", "db-read":
		return observation.KindReads
	case "writes", "db-write":
		return observation.KindWrites
	}

	switch strings.ToLower(strings.TrimSpace(edge.Protocol)) {
	case "grpc", "grpcs":
		return observation.KindCallsGRPC
	case "graphql":
		return observation.KindCallsGraphQL
	default:
		return observation.KindCallsService
	}
}

func inferTLS(protocol string) (tlsEnabled, known bool) {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "https", "grpcs", "tls", "wss":
		return true, true
	case "http", "ws":
		return false, true
	default:
		return false, false
	}
}
