package redact

import (
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/inclaro/concordia/internal/yamlparse"
)

const (
	keyData         = "data"
	keyStringData   = "stringData"
	lastAppliedConf = "kubectl.kubernetes.io/last-applied-configuration"
	nullTag         = "!!null"
	boolTag         = "!!bool"
)

// envKeys are the keys whose children are environment variables or build arguments.
var envKeys = map[string]struct{}{
	"environment": {}, "env": {}, "args": {}, "build_args": {}, "variables": {},
}

var documentSeparator = regexp.MustCompile(`^(---|\.{3})(\s|$)`)

type lineRange struct {
	from int
	stop int
}

type walkFlags struct {
	secret bool
	flow   bool
	env    bool
}

func (f walkFlags) inNode(n *yaml.Node) walkFlags {
	if n.Style&yaml.FlowStyle != 0 {
		f.flow = true
	}

	return f
}

func (f walkFlags) withEnv(env bool) walkFlags {
	f.env = env

	return f
}

func (f walkFlags) withSecret(secret bool) walkFlags {
	f.secret = secret

	return f
}

// yamlPass redacts the values of Kubernetes, Compose, Helm, and JSON documents by structure:
// Secret `data` and `stringData`, environment values with a sensitive name, and any scalar
// under a sensitive key. A document that does not parse gets the line pass of key-value text.
func yamlPass(buf *buffer) {
	start := 0

	for i := 0; i <= len(buf.lines); i++ {
		if i < len(buf.lines) && !documentSeparator.MatchString(buf.lines[i].text) {
			continue
		}

		yamlDocument(buf, lineRange{from: start, stop: i})

		start = i + 1
	}
}

// yamlDocument redacts the lines in span (stop exclusive), which are one YAML document.
func yamlDocument(buf *buffer, span lineRange) {
	if span.from >= span.stop {
		return
	}

	texts := make([]string, 0, span.stop-span.from)
	for _, l := range buf.lines[span.from:span.stop] {
		texts = append(texts, l.text)
	}

	root, problems := yamlparse.ParseNode([]byte(strings.Join(texts, "\n")))
	if len(problems) > 0 {
		keyValuePass(buf, span.from, span.stop, false)

		return
	}

	if root == nil {
		return
	}

	p := &yamlWalk{buf: buf, offset: span.from, done: map[*yaml.Node]struct{}{}, visiting: map[*yaml.Node]bool{}}
	p.walk(root, walkFlags{})
	buf.apply(p.edits)

	for _, d := range p.drops {
		buf.drop(d[0], d[1])
	}
}

type yamlWalk struct {
	buf      *buffer
	done     map[*yaml.Node]struct{}
	visiting map[*yaml.Node]bool
	edits    []edit
	drops    [][2]int
	offset   int
}

func isScalar(n *yaml.Node) bool { return n != nil && n.Kind == yaml.ScalarNode }

// scalarPair says whether both nodes are scalars.
func scalarPair(a, b *yaml.Node) bool { return isScalar(a) && isScalar(b) }

// isCollection says whether n is a mapping or a list.
func isCollection(n *yaml.Node) bool {
	return n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode
}

func (p *yamlWalk) walk(node *yaml.Node, flags walkFlags) {
	node = aliasTarget(node)
	if p.visiting[node] {
		return
	}

	p.visiting[node] = true
	defer delete(p.visiting, node)

	switch node.Kind {
	case yaml.MappingNode:
		p.mapping(node, flags.inNode(node))
	case yaml.SequenceNode:
		p.sequence(node, flags.inNode(node).withEnv(false))
	case yaml.DocumentNode, yaml.ScalarNode, yaml.AliasNode:
		for _, child := range node.Content {
			p.walk(child, flags)
		}
	}
}

func isSecretMapping(n *yaml.Node) bool {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if isSecretKindPair(n.Content[i], n.Content[i+1]) {
			return true
		}
	}

	return false
}

func isSecretKindPair(key, val *yaml.Node) bool {
	if key.Value != "kind" {
		return false
	}

	return isScalar(val) && val.Value == "Secret"
}

func (p *yamlWalk) mapping(n *yaml.Node, flags walkFlags) {
	entryFlags := flags.withSecret(isSecretMapping(n))

	for i := 0; i+1 < len(n.Content); i += 2 {
		p.entry(n.Content[i], n.Content[i+1], entryFlags)
	}
}

// aliasTarget keeps replacements at the anchor's source position.
func aliasTarget(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		return n.Alias
	}

	return n
}

// merge applies inherited entries in the receiving mapping's Secret context.
func (p *yamlWalk) merge(node *yaml.Node, flags walkFlags) {
	node = aliasTarget(node)
	if p.visiting[node] {
		return
	}

	p.visiting[node] = true
	defer delete(p.visiting, node)

	nextFlags := flags.inNode(node)
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			p.entry(node.Content[i], node.Content[i+1], nextFlags)
		}

		return
	}

	for _, child := range node.Content {
		p.merge(child, nextFlags)
	}
}

// entry redacts one `key: value` pair of a mapping. flags.secret says that the mapping is a Secret.
func (p *yamlWalk) entry(key, val *yaml.Node, flags walkFlags) {
	val = aliasTarget(val)

	switch {
	case key.Tag == "!!merge":
		p.merge(val, flags)
	case !isScalar(key):
		p.walk(val, flags)
	case isSecretData(flags, key, val):
		p.secretData(val, flags.inNode(val))
	case isScalar(val) && isSecretScalarKey(key):
		p.redactScalar(val, key, ClassSecretData, flags.flow)
	case isEnvContainer(key, val):
		p.envContainer(val, flags.inNode(val))
	case holdsSecretValues(key, val):
		p.redactAll(val, key, flags.inNode(val))
	default:
		p.walk(val, flags)
	}
}

// isSecretData says whether the entry is the `data` or `stringData` mapping of a Secret.
func isSecretData(flags walkFlags, key, val *yaml.Node) bool {
	if !flags.secret || val.Kind != yaml.MappingNode {
		return false
	}

	return key.Value == keyData || key.Value == keyStringData
}

// isEnvContainer says whether the entry is a mapping or list of environment variables.
func isEnvContainer(key, val *yaml.Node) bool { return isEnvKey(key) && isCollection(val) }

// isSecretScalarKey says whether a scalar under the key is a secret value.
func isSecretScalarKey(key *yaml.Node) bool {
	return key.Value == lastAppliedConf || sensitiveName(key.Value)
}

// holdsSecretValues says whether a sensitive key holds a list or mapping of secret values. A key
// that lists the names of secrets holds references, and a marker list is already redacted.
func holdsSecretValues(key, val *yaml.Node) bool {
	if key.Value == keySecrets || !sensitiveName(key.Value) {
		return false
	}

	return isCollection(val) && !isMarkerList(val)
}

// secretData redacts every value of the `data` or `stringData` mapping of a Secret.
func (p *yamlWalk) secretData(val *yaml.Node, flags walkFlags) {
	for j := 0; j+1 < len(val.Content); j += 2 {
		p.redactScalar(aliasTarget(val.Content[j+1]), val.Content[j], ClassSecretData, flags.flow)
	}
}

// envContainer walks the mapping or list that an environment key holds.
func (p *yamlWalk) envContainer(val *yaml.Node, flags walkFlags) {
	if val.Kind == yaml.MappingNode {
		p.envMapping(val, flags)

		return
	}

	p.sequence(val, flags.withEnv(true))
}

// redactAll redacts every scalar below n with the property of key, the sensitive key that holds n. A
// nested key that names a reference to a secret (secretName, tokenFile) keeps its value.
func (p *yamlWalk) redactAll(node, key *yaml.Node, flags walkFlags) {
	node = aliasTarget(node)
	if p.visiting[node] {
		return
	}

	p.visiting[node] = true
	defer delete(p.visiting, node)

	if node.Kind == yaml.MappingNode {
		p.redactAllMapping(node, key, flags)

		return
	}

	for _, child := range node.Content {
		p.redactChild(child, child, key, flags)
	}
}

// redactAllMapping redacts the values of a mapping. A mapping key is not a value, and a pointer stays.
func (p *yamlWalk) redactAllMapping(node, key *yaml.Node, flags walkFlags) {
	for i := 1; i < len(node.Content); i += 2 {
		name := node.Content[i-1]
		if isScalar(name) && isPointerName(name.Value) {
			continue
		}

		p.redactChild(node.Content[i], name, key, flags)
	}
}

// redactChild redacts a scalar child, and looks below any other child that is not a marker. A value
// that spans lines continues at a deeper indentation than its owner, the key or item that holds it.
func (p *yamlWalk) redactChild(child, owner, key *yaml.Node, flags walkFlags) {
	child = aliasTarget(child)
	if isScalar(child) {
		p.redactScalarAs(child, owner, redaction{property: key.Value, class: ClassSecretData, flow: flags.flow})

		return
	}

	if !isMarkerList(child) {
		p.redactAll(child, key, flags.inNode(child))
	}
}

// keySecrets is the Compose and Kubernetes key that lists the names of secrets: references, not values.
const keySecrets = "secrets"

// markerBody is a marker without its opening bracket.
const markerBody = "REDACTED:"

// isMarkerList says whether n is a marker that a previous pass wrote and that reads as a flow list:
// `[REDACTED:secret-data]`.
func isMarkerList(n *yaml.Node) bool {
	if n.Kind != yaml.SequenceNode || len(n.Content) != 1 {
		return false
	}

	if n.Style&yaml.FlowStyle == 0 {
		return false
	}

	item := n.Content[0]

	return isScalar(item) && strings.HasPrefix(item.Value, markerBody)
}

func isEnvKey(key *yaml.Node) bool {
	_, ok := envKeys[key.Value]

	return ok
}

// envMapping: `KEY: value` pairs. A sensitive name gives env-value.
func (p *yamlWalk) envMapping(n *yaml.Node, flags walkFlags) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, val := n.Content[i], aliasTarget(n.Content[i+1])

		if scalarPair(key, val) && sensitiveName(key.Value) {
			p.redactScalar(val, key, ClassEnvValue, flags.flow)

			continue
		}

		p.walk(val, flags)
	}
}

// sequence walks the items of a list. In an environment list (`env`, `args`, Compose
// `environment`) a text item `KEY=value` is an assignment.
func (p *yamlWalk) sequence(n *yaml.Node, flags walkFlags) {
	for _, item := range n.Content {
		switch {
		case item.Kind == yaml.MappingNode:
			p.namedValue(item, flags.inNode(item))
			p.walk(item, flags)
		case flags.env && isScalar(item):
			p.redactAfterEquals(item, flags.flow)
		default:
			p.walk(item, flags)
		}
	}
}

// namedValue handles a mapping with `name: DB_PASSWORD` and `value: x`: the Kubernetes env item.
func (p *yamlWalk) namedValue(n *yaml.Node, flags walkFlags) {
	var name, value, valueKey *yaml.Node

	for i := 0; i+1 < len(n.Content); i += 2 {
		switch n.Content[i].Value {
		case "name":
			name = aliasTarget(n.Content[i+1])
		case "value":
			value, valueKey = aliasTarget(n.Content[i+1]), n.Content[i]
		}
	}

	if scalarPair(name, value) && sensitiveName(name.Value) {
		p.redactScalarAs(value, valueKey, redaction{property: name.Value, class: ClassEnvValue, flow: flags.flow})
	}
}
