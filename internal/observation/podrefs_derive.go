package observation

import (
	"strings"

	"github.com/inclaro/concordia/internal/digest"
)

const (
	// PodTemplateRefRule is the derivation rule of pod-template reference facts
	// derived from plain Kubernetes manifests when the provider omits them.
	PodTemplateRefRule = "pod-template-ref-crosscheck"
	// PodTemplateRefRuleVersion is the version of PodTemplateRefRule.
	PodTemplateRefRuleVersion = 1

	synthResourcePrefix = synthPrefix + "resource:"
)

// PodRefInput supplies the workspace files and reader for DerivePodTemplateRefs.
type PodRefInput struct {
	Attribute func(path string) []string
	Read      func(path string) ([]byte, error)
	ClusterOf func(env string) string
	Files     []string
}

// DerivePodTemplateRefs reads plain Kubernetes workload manifests in the
// declared environments and derives missing pod-template reference edges
// (`uses-runtime-identity`, `references-secret`, `references-configuration`,
// `references-storage`) when CBM did not emit them. It uses the same YAML
// allow-list as CrossCheck (never reading secret values or env values).
//
// Targets that are not declared in any manifest or provider node still produce
// `target-not-declared` gaps in CrossCheck; here we only derive edges when the
// target is declared in the environment (or globally in the provider) so
// forbidden rules cannot falsely pass on missing CBM pod-template edges (D5).
func DerivePodTemplateRefs(result *EvidenceQueryResult, input *PodRefInput) int {
	if !validPodRefInput(result, input) {
		return 0
	}

	crosser := collectPodRefManifests(result, input)
	deriver := newPodRefDeriver(result, crosser, input.ClusterOf)
	added := deriver.deriveAll()

	if len(added) == 0 {
		return 0
	}

	mergeSynthNodes(result, deriver.synthNodes)
	result.Edges = append(result.Edges, added...)
	SortEdges(result.Edges, result.Nodes)

	return len(added)
}

func validPodRefInput(result *EvidenceQueryResult, input *PodRefInput) bool {
	if result == nil || input == nil {
		return false
	}

	if input.Attribute == nil || input.Read == nil {
		return false
	}

	return len(input.Files) > 0
}

func collectPodRefManifests(result *EvidenceQueryResult, input *PodRefInput) *crossChecker {
	crosser := &crossChecker{
		in:       &CrossCheckInput{Attribute: input.Attribute, Read: input.Read, Evidence: result, Files: input.Files},
		provider: newProviderIndex(result),
		decls:    map[string]map[string][]string{},
	}
	res := CrossCheckResult{}

	files := crossFiles(crosser.in)
	for _, file := range files {
		crosser.readFile(&crossFile{path: file, files: files}, &res)
	}

	crosser.declareProvider()

	return crosser
}

func mergeSynthNodes(result *EvidenceQueryResult, synthNodes map[string]ObservedNode) {
	if len(synthNodes) == 0 {
		return
	}

	if result.Nodes == nil {
		result.Nodes = map[string]ObservedNode{}
	}

	for id := range synthNodes {
		result.Nodes[id] = synthNodes[id]
	}
}

type existingPodRefKey struct {
	kind       CanonicalEdgeKind
	env        string
	srcKind    string
	srcNS      string
	srcName    string
	targetKind string
	targetNS   string
	targetName string
}

type resourceLookupKey struct {
	env       string
	kind      string
	namespace string
	name      string
}

type podRefKindKey struct {
	kind string
	mode string
}

type workloadDocEnv struct {
	doc *manifestDoc
	env string
}

type synthResourceSpec struct {
	env       string
	group     string
	kind      string
	namespace string
	name      string
	filePath  string
	line      int
}

type podRefEdgeSpec struct {
	kind   CanonicalEdgeKind
	fromID string
	toID   string
	env    string
	mode   string
}

type podRefDeriver struct {
	result     *EvidenceQueryResult
	crosser    *crossChecker
	clusterOf  func(string) string
	existing   map[existingPodRefKey]bool
	byKey      map[resourceLookupKey]string
	synthNodes map[string]ObservedNode
	template   EvidenceEdge
}

func newPodRefDeriver(result *EvidenceQueryResult, crosser *crossChecker, clusterOf func(string) string) *podRefDeriver {
	deriver := &podRefDeriver{
		result:     result,
		crosser:    crosser,
		clusterOf:  clusterOf,
		existing:   map[existingPodRefKey]bool{},
		byKey:      map[resourceLookupKey]string{},
		synthNodes: map[string]ObservedNode{},
		template:   podRefTemplate(result),
	}

	deriver.indexNodes()
	deriver.indexExistingEdges()

	return deriver
}

func (d *podRefDeriver) indexNodes() {
	for nodeID := range d.result.Nodes {
		node := d.result.Nodes[nodeID]
		if node.Label != labelResource {
			continue
		}

		parsed, err := ParseObjKey(node.Properties[propObjKey])
		if err != nil {
			continue
		}

		key := resourceLookupKey{
			env:       node.Environment,
			kind:      parsed.Kind,
			namespace: normalizedObjNamespace(&parsed),
			name:      parsed.Name,
		}
		if _, exists := d.byKey[key]; !exists {
			d.byKey[key] = nodeID
		}
	}
}

func (d *podRefDeriver) indexExistingEdges() {
	for _, edge := range d.result.Edges {
		if !isPodRefKind(edge.Kind) {
			continue
		}

		src, okSrc := d.result.Nodes[edge.From]
		dst, okDst := d.result.Nodes[edge.To]

		if !okSrc || !okDst {
			continue
		}

		srcObj, errS := ParseObjKey(src.Properties[propObjKey])
		dstObj, errD := ParseObjKey(dst.Properties[propObjKey])

		if errS != nil || errD != nil {
			continue
		}

		d.existing[existingPodRefKey{
			kind:       edge.Kind,
			env:        edge.Environment,
			srcKind:    srcObj.Kind,
			srcNS:      normalizedObjNamespace(&srcObj),
			srcName:    srcObj.Name,
			targetKind: dstObj.Kind,
			targetNS:   normalizedObjNamespace(&dstObj),
			targetName: dstObj.Name,
		}] = true
	}
}

func normalizedObjNamespace(obj *ObjKey) string {
	return cleanNamespace(obj.Namespace)
}

func cleanNamespace(ns string) string {
	if ns == objKeyClusterScoped || ns == "?" {
		return ""
	}

	return ns
}

var podRefKinds = map[CanonicalEdgeKind]bool{
	KindUsesRuntimeIdentity:     true,
	KindReferencesSecret:        true,
	KindReferencesConfiguration: true,
	KindReferencesStorage:       true,
}

var podRefKindMap = map[podRefKindKey]CanonicalEdgeKind{
	{kind: kindServiceAcct, mode: refSA}:    KindUsesRuntimeIdentity,
	{kind: kindSecret, mode: refVolume}:     KindReferencesSecret,
	{kind: kindSecret, mode: refEnv}:        KindReferencesSecret,
	{kind: kindSecret, mode: refEnvFrom}:    KindReferencesSecret,
	{kind: kindConfigMap, mode: refVolume}:  KindReferencesConfiguration,
	{kind: kindConfigMap, mode: refEnv}:     KindReferencesConfiguration,
	{kind: kindConfigMap, mode: refEnvFrom}: KindReferencesConfiguration,
	{kind: kindPVC, mode: refVolume}:        KindReferencesStorage,
}

func isPodRefKind(kind CanonicalEdgeKind) bool {
	return podRefKinds[kind]
}

func canonicalKindForPodRef(ref *reference) (CanonicalEdgeKind, bool) {
	kind, ok := podRefKindMap[podRefKindKey{kind: ref.kind, mode: ref.mode}]

	return kind, ok
}

func isDerivableWorkloadDoc(doc *manifestDoc) bool {
	if !IsWorkloadKind(doc.kind) || doc.name == "" {
		return false
	}

	return !strings.Contains(doc.name, templateMarker)
}

func (d *podRefDeriver) deriveAll() []*EvidenceEdge {
	var added []*EvidenceEdge

	for _, doc := range d.crosser.docs {
		if !isDerivableWorkloadDoc(doc) {
			continue
		}

		for _, env := range doc.envs {
			added = append(added, d.deriveDoc(&workloadDocEnv{doc: doc, env: env})...)
		}
	}

	return added
}

func (d *podRefDeriver) deriveDoc(target *workloadDocEnv) []*EvidenceEdge {
	var added []*EvidenceEdge

	seen := map[existingPodRefKey]bool{}

	for _, ref := range podRefs(target.doc) {
		kind, ok := canonicalKindForPodRef(&ref)
		if !ok || strings.Contains(ref.name, templateMarker) {
			continue
		}

		if !d.crosser.declared(&declaredTarget{env: target.env, ref: &ref}) {
			continue
		}

		ekey := existingPodRefKey{
			kind:       kind,
			env:        target.env,
			srcKind:    target.doc.kind,
			srcNS:      cleanNamespace(target.doc.namespace),
			srcName:    target.doc.name,
			targetKind: ref.kind,
			targetNS:   cleanNamespace(ref.namespace),
			targetName: ref.name,
		}

		if d.existing[ekey] || seen[ekey] {
			continue
		}

		seen[ekey] = true

		added = append(added, d.buildEdge(target, &ref, kind))
	}

	return added
}

func (d *podRefDeriver) buildEdge(target *workloadDocEnv, ref *reference, kind CanonicalEdgeKind) *EvidenceEdge {
	fromID := d.ensureWorkloadNode(target)
	toID := d.ensureTargetNode(&declaredTarget{env: target.env, ref: ref})

	edge := d.template
	edge.ID = podRefEdgeID(&podRefEdgeSpec{kind: kind, fromID: fromID, toID: toID, env: target.env, mode: ref.mode})
	edge.Kind = kind
	edge.From = fromID
	edge.To = toID
	edge.SourceLabel = labelResource
	edge.TargetLabel = labelResource
	edge.Environment = target.env
	edge.Properties = map[string]string{"ref": ref.mode}
	edge.Derivation = &Derivation{Rule: PodTemplateRefRule, Version: PodTemplateRefRuleVersion, Inputs: []string{fromID}}

	if target.doc.path != "" {
		edge.SourceSpan = &SourceSpan{Path: target.doc.path, Line: ref.line}
	}

	return &edge
}

func (d *podRefDeriver) ensureWorkloadNode(target *workloadDocEnv) string {
	doc := target.doc
	wantNS := cleanNamespace(doc.namespace)

	for _, r := range d.crosser.provider.resources(doc.path, doc.kind, doc.name, target.env) {
		if cleanNamespace(r.namespace) == wantNS && len(r.ids) > 0 {
			return r.ids[0]
		}
	}

	lookup := resourceLookupKey{env: target.env, kind: doc.kind, namespace: doc.namespace, name: doc.name}
	if id, ok := d.lookupResource(&lookup); ok {
		return id
	}

	return d.synthesizeResource(&synthResourceSpec{
		env:       target.env,
		group:     doc.apiGroup(),
		kind:      doc.kind,
		namespace: doc.namespace,
		name:      doc.name,
		filePath:  doc.path,
		line:      doc.line(doc.root),
	})
}

func (d *manifestDoc) apiGroup() string {
	if group, _, hasSlash := strings.Cut(d.apiVersion, "/"); hasSlash && group != "" {
		return group
	}

	return "core"
}

func (d *podRefDeriver) ensureTargetNode(target *declaredTarget) string {
	ref := target.ref
	lookup := resourceLookupKey{env: target.env, kind: ref.kind, namespace: ref.namespace, name: ref.name}

	if id, ok := d.lookupResource(&lookup); ok {
		return id
	}

	return d.synthesizeResource(&synthResourceSpec{
		env:       target.env,
		group:     "core",
		kind:      ref.kind,
		namespace: ref.namespace,
		name:      ref.name,
	})
}

func (d *podRefDeriver) lookupResource(query *resourceLookupKey) (string, bool) {
	for _, candidate := range []resourceLookupKey{
		{env: query.env, kind: query.kind, namespace: query.namespace, name: query.name},
		{env: query.env, kind: query.kind, namespace: "", name: query.name},
		{env: "", kind: query.kind, namespace: query.namespace, name: query.name},
		{env: "", kind: query.kind, namespace: "", name: query.name},
	} {
		if id, ok := d.byKey[candidate]; ok {
			return id, true
		}
	}

	return "", false
}

func (d *podRefDeriver) synthesizeResource(spec *synthResourceSpec) string {
	objNS := spec.namespace
	if objNS == "" {
		objNS = "?"
	}

	objKey := spec.group + "/" + spec.kind + "/" + objNS + "/" + spec.name
	synthID := synthResourcePrefix + spec.env + "/" + objKey

	if _, exists := d.synthNodes[synthID]; !exists {
		cluster := clusterFor(spec.env, d.clusterOf)

		node := ObservedNode{
			ObservedID:    synthID,
			Label:         labelResource,
			QualifiedName: objKey,
			Kind:          spec.kind,
			FilePath:      spec.filePath,
			StartLine:     spec.line,
			Environment:   spec.env,
			Resolution:    ResolutionUnbound,
			Properties:    map[string]string{propObjKey: objKey, "kind": spec.kind},
		}

		if scoped, err := ScopedIDFromObjKey(spec.env, cluster, objKey); err == nil {
			node.ScopedID = scoped.String()
		}

		d.synthNodes[synthID] = node
	}

	d.byKey[resourceLookupKey{env: spec.env, kind: spec.kind, namespace: spec.namespace, name: spec.name}] = synthID

	return synthID
}

func podRefTemplate(result *EvidenceQueryResult) EvidenceEdge {
	edge := EvidenceEdge{
		Confidence:           ConfidenceSyntactic,
		Role:                 RoleParsedSourceFact,
		Resolution:           ResolutionExact,
		ResolutionMethod:     "derived:" + PodTemplateRefRule,
		NormalizationVersion: NormalizationVersion,
	}

	if len(result.Edges) > 0 {
		edge.GraphGeneration = result.Edges[0].GraphGeneration
		edge.Analyzer = result.Edges[0].Analyzer
	}

	return edge
}

func podRefEdgeID(spec *podRefEdgeSpec) string {
	payload := string(spec.kind) + "\x1f" + spec.fromID + "\x1f" + spec.toID + "\x1f" + spec.env + "\x1f" + spec.mode

	return "cbm-edge:" + digest.SHA256HexString(payload)[:edgeIDHexLength]
}
