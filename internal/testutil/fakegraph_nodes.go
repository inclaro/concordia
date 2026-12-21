package testutil

import (
	"maps"
	"path"
	"strconv"
	"strings"
)

// FileNode makes a `File` node for a path.
func FileNode(id, filePath string) FakeNode {
	withoutExt := strings.TrimSuffix(filePath, path.Ext(filePath))

	return FakeNode{
		ID:    id,
		Label: fileLabel,
		QN:    strings.ReplaceAll(withoutExt, "/", ".") + ".__file__",
		Path:  filePath,
	}
}

// Discriminators are the edge properties that CBM 0.12.1 uses to tell the
// meaning of an infrastructure edge: `via`, `ref`, `kind`, `strategy`,
// `syntax` and `tier`. Empty values are not set.
type Discriminators struct {
	Via      string
	Ref      string
	Kind     string
	Strategy string
	Syntax   string
	Tier     string
}

// Props gives the discriminators as edge properties. Empty values are left out.
func (d Discriminators) Props() map[string]string { //nolint:gocritic // a literal of six strings: a pointer receiver would not work on a literal.
	props := map[string]string{}

	for name, value := range map[string]string{
		"via": d.Via, "ref": d.Ref, "kind": d.Kind, "strategy": d.Strategy, "syntax": d.Syntax, "tier": d.Tier,
	} {
		if value != "" {
			props[name] = value
		}
	}

	return props
}

// InfraNodeSpec describes a node of any label with a file path and properties.
type InfraNodeSpec struct {
	Props map[string]string
	ID    string
	Label string
	QN    string
	Path  string
}

// InfraNode makes a node of any label with a file path and properties, for
// example a `Resource`, `Image`, `Module`, `Chart` or `EnvVar`. The qualified
// name has no project prefix; a pseudo node such as `__image__<repo>` has
// no file path.
func InfraNode(spec *InfraNodeSpec) FakeNode {
	return FakeNode{ID: spec.ID, Label: spec.Label, QN: spec.QN, Path: spec.Path, Props: maps.Clone(spec.Props)}
}

// ADRNode makes an `ADR` node of a decision file (CBM 0.12.1 observations, O12). The qualified name is
// `<file path with dots, without extension>.__adr__` and the start line is 1. The properties are those that the
// provider gives: `adr_id`, `title`, `status`, `status_text`, `date`, `deciders`, `superseded_by`.
func ADRNode(id, filePath string, props map[string]string) FakeNode {
	withoutExt := strings.TrimSuffix(filePath, path.Ext(filePath))

	return FakeNode{
		ID:    id,
		Label: "ADR",
		QN:    strings.ReplaceAll(withoutExt, "/", ".") + ".__adr__",
		Path:  filePath,
		Line:  1,
		Props: maps.Clone(props),
	}
}

// Namespace markers of a Resource `obj_key` (CBM 0.12.1 observations, O2).
const (
	// ClusterScoped is the namespace part of the obj_key of a cluster-scoped kind.
	ClusterScoped = "_"
	// NamespaceUnknown is the namespace part of the obj_key of a namespaced kind whose manifest has no namespace.
	NamespaceUnknown = "?"
)

// ResourceKey identifies a Resource: `<group>/<Kind>/<namespace>/<name>`.
// Use "core" for the core API group, ClusterScoped for a cluster-scoped kind
// and NamespaceUnknown for a manifest without namespace.
type ResourceKey struct {
	Group     string
	Kind      string
	Namespace string
	Name      string
}

// ObjKey gives `<group>/<Kind>/<namespace>/<name>`, the `obj_key` of a Resource.
func ObjKey(key *ResourceKey) string {
	return key.Group + "/" + key.Kind + "/" + key.Namespace + "/" + key.Name
}

// ResourceNodeSpec describes a `Resource` node of a manifest document.
type ResourceNodeSpec struct {
	ID        string
	Path      string
	Group     string
	Kind      string
	Namespace string
	Name      string
}

// ResourceNode makes a `Resource` node of a manifest document, with the
// properties `kind`, `group`, `namespace`, `obj_key` and `source: k8s`. Its
// qualified name is `<file path with dots>::<obj_key>`, so the same obj_key in
// two files gives two nodes.
func ResourceNode(spec *ResourceNodeSpec) FakeNode {
	objKey := ObjKey(&ResourceKey{Group: spec.Group, Kind: spec.Kind, Namespace: spec.Namespace, Name: spec.Name})

	return FakeNode{
		ID:    spec.ID,
		Label: "Resource",
		QN:    strings.ReplaceAll(spec.Path, "/", ".") + "::" + objKey,
		Path:  spec.Path,
		Props: map[string]string{
			"source": "k8s", "group": spec.Group, "kind": spec.Kind, "namespace": spec.Namespace, "obj_key": objKey, "name": spec.Name,
		},
	}
}

// ImageNode makes an `Image` node: one for each repository, with no file path,
// no tag and no digest (O3).
func ImageNode(id, repository string) FakeNode {
	registry := "unknown"
	if first, _, found := strings.Cut(repository, "/"); found && strings.ContainsAny(first, ".:") {
		registry = first
	}

	return FakeNode{
		ID:    id,
		Label: "Image",
		QN:    "__image__" + repository,
		Props: map[string]string{"repository": repository, "registry": registry},
	}
}

// DiagramNodeSpec describes a `Diagram` node of a diagram block.
type DiagramNodeSpec struct {
	ID      string
	Path    string
	Section string
	Kind    string
	Format  string
	Ordinal int
}

// DiagramNode makes a `Diagram` node of a diagram block. The qualified name is
// `<file path without extension, "/" as ".">.<section>#diagram-<ordinal>`, as
// CBM 0.12.1 gives it (O12); Kind and Format are `diagram_kind` and `format`.
func DiagramNode(spec *DiagramNodeSpec) FakeNode {
	stem := strings.ReplaceAll(strings.TrimSuffix(spec.Path, path.Ext(spec.Path)), "/", ".")

	return FakeNode{
		ID:    spec.ID,
		Label: "Diagram",
		QN:    stem + "." + spec.Section + "#diagram-" + strconv.Itoa(spec.Ordinal),
		Path:  spec.Path,
		Props: map[string]string{"diagram_kind": spec.Kind, "format": spec.Format},
	}
}

// DiagramElementSpec describes a `DiagramElement` node of a diagram.
type DiagramElementSpec struct {
	Diagram     *FakeNode
	ID          string
	ElementID   string
	ElementKind string
	Label       string
}

// DiagramElementNode makes a `DiagramElement` node of a diagram. Its
// qualified name is `<diagram qualified name>.<element_id>`; ElementID is the
// node ID that the author wrote in the diagram source. Its `name` is the node
// ID, as CBM 0.12.1 gives it for a node without a label text (O12).
func DiagramElementNode(spec *DiagramElementSpec) FakeNode {
	labeled := *spec
	if labeled.Label == "" {
		labeled.Label = labeled.ElementID
	}

	return DiagramElementLabeled(&labeled)
}

// DiagramElementLabeled is DiagramElementNode for a node with a label text:
// `api[Orders API]` has the element_id `api` and the name `Orders API`.
func DiagramElementLabeled(spec *DiagramElementSpec) FakeNode {
	return FakeNode{
		ID:    spec.ID,
		Label: "DiagramElement",
		QN:    spec.Diagram.QN + "." + spec.ElementID,
		Path:  spec.Diagram.Path,
		Props: map[string]string{"element_id": spec.ElementID, "element_kind": spec.ElementKind, fakeNameProp: spec.Label},
	}
}

// fakeNameProp is the key in FakeNode.Props of the node property `name`. CBM
// keeps it out of `properties(n)`; the fake gives it in the column `n.name`.
const fakeNameProp = "name"

// DiagramEdgeSpec describes a `DIAGRAM_ARROW` edge from Tail to Head.
type DiagramEdgeSpec struct {
	Tail  *FakeNode
	Head  *FakeNode
	Label string
	Style string
	Line  int
}

// DiagramArrowEdge makes a `DIAGRAM_ARROW` edge from the element at the tail
// to the element at the head. Empty label, style and line are not set.
func DiagramArrowEdge(spec *DiagramEdgeSpec) FakeEdge {
	props := map[string]string{}

	if spec.Label != "" {
		props["label"] = spec.Label
	}

	if spec.Style != "" {
		props["style"] = spec.Style
	}

	if spec.Line > 0 {
		props["line"] = strconv.Itoa(spec.Line)
	}

	return FakeEdge{From: spec.Tail, To: spec.Head, Type: "DIAGRAM_ARROW", Props: props}
}

// NewEdge makes an edge with properties.
func NewEdge(from, to *FakeNode, edgeType string, props map[string]string) FakeEdge {
	return FakeEdge{From: from, To: to, Type: edgeType, Props: maps.Clone(props)}
}

// InfraEdgeSpec describes an edge with discriminators and further properties.
type InfraEdgeSpec struct {
	From           *FakeNode
	To             *FakeNode
	Extra          map[string]string
	Type           string
	Discriminators Discriminators
}

// InfraEdge makes an edge with discriminators and further properties
// (`container`, `image`, `line`, ...). A property in Extra wins over a
// discriminator of the same name.
func InfraEdge(spec *InfraEdgeSpec) FakeEdge {
	props := spec.Discriminators.Props()
	maps.Copy(props, spec.Extra)

	return FakeEdge{From: spec.From, To: spec.To, Type: spec.Type, Props: props}
}
