package prove

import (
	"fmt"

	"github.com/inclaro/concordia/internal/assurance"
	"github.com/inclaro/concordia/internal/assurance/evidence"
	"github.com/inclaro/concordia/internal/assurance/plan"
	"github.com/inclaro/concordia/internal/assurance/render"
	"github.com/inclaro/concordia/internal/binding"
	"github.com/inclaro/concordia/internal/conformance"
	"github.com/inclaro/concordia/internal/observation"
	"github.com/inclaro/concordia/internal/policy"
	"github.com/inclaro/concordia/internal/workspace"
)

const (
	proveEnv         = "prove"
	proveNamespace   = "default"
	proveDefaultPort = 5432
	proveSAName      = "prove-shared-sa"
	proveSecretName  = "prove-target-secret"
	kindDeployment   = "Deployment"
	nameProveSrc     = "prove-src"
	nameProveDst     = "prove-dst"
	labelAppKey      = "app"
	tfModeManaged    = "managed"
	tfActionCreate   = "create"
	attrID           = "id"
	rbacAPIGroup     = "rbac.authorization.k8s.io"
)

type effectiveAccessSpec struct {
	access *policy.EffectiveAccess
	src    string
	dst    string
}

type workloadBindingSpec struct {
	calmID string
	kind   string
	name   string
}

type typedMutantContext struct {
	rulePlan   *policy.RulePlan
	src        string
	dst        string
	kind       observation.CanonicalEdgeKind
	allNodeIDs []string
}

type typedDescriptor struct {
	operator   string
	desc       string
	nativeKind string
}

type typedScope struct {
	firstEnv string
	envs     []workspace.Environment
}

type externalMutantSpec struct {
	cfg      *workspace.Assurance
	evidence *evidence.Evidence
	operator string
	desc     string
	binds    []binding.Binding
}

func buildEffectiveAccessMutants(rulePlan *policy.RulePlan) (mutants []syntheticMutant, reason string) {
	spec, reason := resolveEffectiveAccessSpec(rulePlan)
	if reason != "" {
		return nil, reason
	}

	switch spec.access.Dimension {
	case policy.DimensionNetwork:
		return []syntheticMutant{
			spec.buildOpenNetpolMutant(),
			spec.buildOpenCloudSGMutant(),
		}, ""
	case policy.DimensionAuthorization:
		return []syntheticMutant{
			spec.buildGrantRBACVerbMutant(),
		}, ""
	default:
		return nil, fmt.Sprintf("unsupported effective-access dimension %q", spec.access.Dimension)
	}
}

func resolveEffectiveAccessSpec(rulePlan *policy.RulePlan) (spec effectiveAccessSpec, reason string) {
	if len(rulePlan.Subjects) == 0 || len(rulePlan.Targets) == 0 {
		return effectiveAccessSpec{}, "effective-access rule has empty subjects or targets"
	}

	access := rulePlan.Predicate.EffectiveAccess
	if access == nil {
		return effectiveAccessSpec{}, "effective-access rule is missing effectiveAccess specification"
	}

	src, dst, ok := distinctSubjectTarget(rulePlan)
	if !ok {
		return effectiveAccessSpec{}, "effective-access rule has identical subject and target"
	}

	return effectiveAccessSpec{
		access: access,
		src:    src,
		dst:    dst,
	}, ""
}

func distinctSubjectTarget(rulePlan *policy.RulePlan) (src, dst string, ok bool) {
	src, dst = rulePlan.Subjects[0], rulePlan.Targets[0]
	if src != dst {
		return src, dst, true
	}

	if len(rulePlan.Targets) > 1 {
		return src, rulePlan.Targets[1], true
	}

	return "", "", false
}

func (spec effectiveAccessSpec) buildOpenNetpolMutant() syntheticMutant {
	ports := effectivePorts(spec.access)
	cPorts, npPorts := buildNetpolPorts(ports)
	operator, desc, ingress := spec.netpolRuleDetails(ports, npPorts)
	res := buildNetpolRenderResult(cPorts, ingress)

	cfg := &workspace.Assurance{
		Evaluators: []workspace.AssuranceEvaluator{{
			Environment: proveEnv,
			Kinds:       []string{workspace.EvaluatorNetworkPolicy},
			Assumes:     []string{"network-policy-enforced"},
		}},
	}
	assurEv := &evidence.Evidence{Renders: []*render.Result{res}}
	binds := []binding.Binding{
		workloadBinding(workloadBindingSpec{calmID: spec.src, kind: kindDeployment, name: nameProveSrc}),
		workloadBinding(workloadBindingSpec{calmID: spec.dst, kind: kindDeployment, name: nameProveDst}),
	}

	return newExternalMutant(&externalMutantSpec{
		operator: operator,
		desc:     desc,
		cfg:      cfg,
		evidence: assurEv,
		binds:    binds,
	})
}

func buildNetpolPorts(ports []int) ([]render.ContainerPort, []render.NetworkPolicyPort) {
	cPorts := make([]render.ContainerPort, len(ports))
	npPorts := make([]render.NetworkPolicyPort, len(ports))

	for i, portNum := range ports {
		cPorts[i] = render.ContainerPort{Protocol: "TCP", ContainerPort: portNum}
		npPorts[i] = render.NetworkPolicyPort{Protocol: "TCP", Port: &render.PortRef{Number: portNum}}
	}

	return cPorts, npPorts
}

func (spec effectiveAccessSpec) netpolRuleDetails(
	ports []int, npPorts []render.NetworkPolicyPort,
) (operator, desc string, ingress []render.NetworkPolicyRule) {
	if spec.access.Expect == policy.ExpectAllowed {
		return "DENY_NETPOL_PORT",
			fmt.Sprintf("inject deny-all NetworkPolicy blocking %s -> %s on port(s) %v", spec.src, spec.dst, ports),
			nil
	}

	return "OPEN_NETPOL_PORT",
		fmt.Sprintf("inject permissive NetworkPolicy ingress from %s to %s on port(s) %v", spec.src, spec.dst, ports),
		[]render.NetworkPolicyRule{{Ports: npPorts}}
}

func buildNetpolRenderResult(cPorts []render.ContainerPort, ingress []render.NetworkPolicyRule) *render.Result {
	srcID := render.ResourceID{Environment: proveEnv, Kind: kindDeployment, Namespace: proveNamespace, Name: nameProveSrc}
	dstID := render.ResourceID{Environment: proveEnv, Kind: kindDeployment, Namespace: proveNamespace, Name: nameProveDst}
	npID := render.ResourceID{Environment: proveEnv, Group: "networking.k8s.io", Kind: "NetworkPolicy", Namespace: proveNamespace, Name: "prove-policy"}

	return &render.Result{
		Environment: proveEnv,
		Tool:        "plain",
		Path:        "__prove__/k8s",
		Level:       "rendered-or-evaluated",
		Confinement: render.ConfinementNone,
		Coverage:    assurance.CoverageComplete,
		Resources: []render.Resource{
			{
				ID:       srcID,
				Location: "__prove__/k8s/src.yaml",
				Workload: &render.Workload{PodLabels: map[string]string{labelAppKey: nameProveSrc}, ServiceAccountName: "default"},
			},
			{
				ID:       dstID,
				Location: "__prove__/k8s/dst.yaml",
				Workload: &render.Workload{PodLabels: map[string]string{labelAppKey: nameProveDst}, ServiceAccountName: "default"},
			},
			{
				ID:       npID,
				Location: "__prove__/k8s/netpol.yaml",
				NetworkPolicy: &render.NetworkPolicy{
					PodSelector: render.LabelSelector{MatchLabels: map[string]string{labelAppKey: nameProveDst}},
					PolicyTypes: []string{"Ingress", "Egress"},
					Ingress:     ingress,
				},
			},
		},
		Occurrences: []render.ContainerOccurrence{{Workload: dstID, Container: labelAppKey, Kind: render.KindContainer, Ports: cPorts}},
		Selections: []render.Selection{{
			Selector: npID,
			Kind:     render.SelectionNetworkPolicy,
			Targets:  []render.ResourceID{dstID},
		}},
	}
}

func (spec effectiveAccessSpec) buildOpenCloudSGMutant() syntheticMutant {
	operator, desc, ingress, egress := spec.cloudSGRuleDetails()
	tfPlan := buildCloudSGPlan(ingress, egress)

	cfg := &workspace.Assurance{
		Evaluators: []workspace.AssuranceEvaluator{{
			Environment: proveEnv,
			Kinds:       []string{workspace.EvaluatorCloudFirewall},
			Assumes:     []string{workspace.AssumeFirewallRulesInPlan},
		}},
	}
	assurEv := &evidence.Evidence{
		Plans: []evidence.Plan{{
			Plan:     tfPlan,
			Coverage: assurance.CoverageComplete,
			Declared: workspace.AssurancePlan{Environment: proveEnv, Tool: "terraform", File: "__prove__/tf/plan.json"},
		}},
	}
	binds := spec.cloudSGBindings()

	return newExternalMutant(&externalMutantSpec{
		operator: operator,
		desc:     desc,
		cfg:      cfg,
		evidence: assurEv,
		binds:    binds,
	})
}

func (spec effectiveAccessSpec) cloudSGRuleDetails() (operator, desc string, ingress, egress []any) {
	fromPort := effectivePorts(spec.access)[0]
	if spec.access.Expect == policy.ExpectAllowed {
		return "CLOSE_CLOUD_SG",
			fmt.Sprintf("inject closed AWS security group blocking %s -> %s on port %d", spec.src, spec.dst, fromPort),
			[]any{},
			[]any{}
	}

	ingress = []any{map[string]any{
		"protocol":    "tcp",
		"from_port":   float64(fromPort),
		"to_port":     float64(fromPort),
		"cidr_blocks": []any{"0.0.0.0/0"},
	}}
	egress = []any{map[string]any{
		"protocol":    "-1",
		"from_port":   float64(0),
		"to_port":     float64(0),
		"cidr_blocks": []any{"0.0.0.0/0"},
	}}

	return "OPEN_CLOUD_SG",
		fmt.Sprintf("inject open AWS security group rule from %s to %s on port %d", spec.src, spec.dst, fromPort),
		ingress,
		egress
}

func buildCloudSGPlan(ingress, egress []any) *plan.Plan {
	return &plan.Plan{
		Coverage: assurance.CoverageComplete,
		Resources: []plan.Resource{
			{
				Address: "aws_instance.prove_src",
				Mode:    tfModeManaged,
				Type:    "aws_instance",
				Name:    "prove_src",
				Actions: []string{tfActionCreate},
				Values: map[string]any{
					attrID:                   "i-prove-src",
					"vpc_security_group_ids": []any{"sg-prove-src"},
				},
			},
			{
				Address: "aws_db_instance.prove_dst",
				Mode:    tfModeManaged,
				Type:    "aws_db_instance",
				Name:    "prove_dst",
				Actions: []string{tfActionCreate},
				Values: map[string]any{
					attrID:                   "db-prove-dst",
					"vpc_security_group_ids": []any{"sg-prove-dst"},
				},
			},
			{
				Address: "aws_security_group.prove_src",
				Mode:    tfModeManaged,
				Type:    "aws_security_group",
				Name:    "prove_src",
				Actions: []string{tfActionCreate},
				Values: map[string]any{
					attrID:    "sg-prove-src",
					"name":    nameProveSrc,
					"ingress": []any{},
					"egress":  egress,
				},
			},
			{
				Address: "aws_security_group.prove_dst",
				Mode:    tfModeManaged,
				Type:    "aws_security_group",
				Name:    "prove_dst",
				Actions: []string{tfActionCreate},
				Values: map[string]any{
					attrID:    "sg-prove-dst",
					"name":    nameProveDst,
					"ingress": ingress,
					"egress":  []any{},
				},
			},
		},
	}
}

func (spec effectiveAccessSpec) cloudSGBindings() []binding.Binding {
	return []binding.Binding{
		{
			ID:              "bind-" + spec.src,
			ArchitectureRef: spec.src,
			Match:           []binding.Match{{Kind: binding.MatchInfraResource, Environment: proveEnv, Address: "aws_instance.prove_src"}},
		},
		{
			ID:              "bind-" + spec.dst,
			ArchitectureRef: spec.dst,
			Match:           []binding.Match{{Kind: binding.MatchInfraResource, Environment: proveEnv, Address: "aws_db_instance.prove_dst"}},
		},
	}
}

func (spec effectiveAccessSpec) buildGrantRBACVerbMutant() syntheticMutant {
	operator, desc, rules := spec.rbacRuleDetails()
	res := buildRBACRenderResult(rules)

	cfg := &workspace.Assurance{
		Evaluators: []workspace.AssuranceEvaluator{{
			Environment: proveEnv,
			Kinds:       []string{workspace.EvaluatorRBAC},
			Assumes:     []string{"rbac-authorizer-enabled"},
		}},
	}
	assurEv := &evidence.Evidence{Renders: []*render.Result{res}}
	binds := []binding.Binding{
		workloadBinding(workloadBindingSpec{calmID: spec.src, kind: kindDeployment, name: nameProveSrc}),
		workloadBinding(workloadBindingSpec{calmID: spec.dst, kind: "Secret", name: proveSecretName}),
	}

	return newExternalMutant(&externalMutantSpec{
		operator: operator,
		desc:     desc,
		cfg:      cfg,
		evidence: assurEv,
		binds:    binds,
	})
}

func (spec effectiveAccessSpec) rbacRuleDetails() (operator, desc string, rules []render.PolicyRule) {
	if spec.access.Expect == policy.ExpectGranted {
		return "REVOKE_RBAC_VERB",
			fmt.Sprintf("inject empty Role denying verbs from %s to %s", spec.src, spec.dst),
			nil
	}

	rules = []render.PolicyRule{{
		APIGroups:     []string{""},
		Resources:     []string{"secrets"},
		ResourceNames: []string{proveSecretName},
		Verbs:         []string{"get", "list", "watch"},
	}}

	return "GRANT_RBAC_VERB",
		fmt.Sprintf("inject Role/RoleBinding granting ServiceAccount of %s `get` verb on %s", spec.src, spec.dst),
		rules
}

func buildRBACRenderResult(rules []render.PolicyRule) *render.Result {
	srcID := render.ResourceID{Environment: proveEnv, Kind: kindDeployment, Namespace: proveNamespace, Name: nameProveSrc}
	dstID := render.ResourceID{Environment: proveEnv, Kind: "Secret", Namespace: proveNamespace, Name: proveSecretName}
	roleID := render.ResourceID{Environment: proveEnv, Group: rbacAPIGroup, Kind: "Role", Namespace: proveNamespace, Name: "prove-role"}
	rbID := render.ResourceID{Environment: proveEnv, Group: rbacAPIGroup, Kind: "RoleBinding", Namespace: proveNamespace, Name: "prove-binding"}

	return &render.Result{
		Environment: proveEnv,
		Tool:        "plain",
		Path:        "__prove__/rbac",
		Level:       "rendered-or-evaluated",
		Confinement: render.ConfinementNone,
		Coverage:    assurance.CoverageComplete,
		Resources: []render.Resource{
			{
				ID:       srcID,
				Location: "__prove__/rbac/src.yaml",
				Workload: &render.Workload{ServiceAccountName: proveSAName},
			},
			{
				ID:       dstID,
				Location: "__prove__/rbac/secret.yaml",
			},
			{
				ID:       roleID,
				Location: "__prove__/rbac/role.yaml",
				Role:     &render.Role{Rules: rules},
			},
			{
				ID:       rbID,
				Location: "__prove__/rbac/binding.yaml",
				Binding: &render.Binding{
					RoleRef:  render.RoleRef{APIGroup: rbacAPIGroup, Kind: "Role", Name: "prove-role"},
					Subjects: []render.Subject{{Kind: "ServiceAccount", Name: proveSAName, Namespace: proveNamespace}},
				},
			},
		},
	}
}

func newExternalMutant(spec *externalMutantSpec) syntheticMutant {
	return syntheticMutant{
		operator:    spec.operator,
		description: spec.desc,
		external: &conformance.ExternalEvaluation{
			Rule: func(evalPlan *policy.RulePlan) ([]conformance.ExternalOutcome, bool) {
				return conformance.EvaluateEffectiveAccess(evalPlan, spec.cfg, spec.evidence, spec.binds)
			},
		},
	}
}

func buildTypedMutant(rulePlan *policy.RulePlan, allNodeIDs []string) (mutants []syntheticMutant, reason string) {
	if rulePlan.Obligation == nil || len(rulePlan.Subjects) == 0 {
		return nil, "typed rule has no obligation or subjects"
	}

	if rulePlan.Obligation.Type != policy.ObligationForbidden {
		return nil, "only forbidden typed obligations are supported for synthetic breach mutants"
	}

	ctx := newTypedMutantContext(rulePlan, allNodeIDs)
	desc := ctx.descriptor()
	extraNodes, extraBinds := ctx.extraTargetEvidence()

	return []syntheticMutant{{
		operator:    desc.operator,
		description: desc.desc,
		edges:       []*observation.EvidenceEdge{ctx.buildEdge(&desc)},
		extraNodes:  extraNodes,
		extraBinds:  extraBinds,
		typed:       ctx.buildTypedContext(),
	}}, ""
}

func newTypedMutantContext(rulePlan *policy.RulePlan, allNodeIDs []string) *typedMutantContext {
	ctx := &typedMutantContext{
		rulePlan:   rulePlan,
		allNodeIDs: allNodeIDs,
		src:        rulePlan.Subjects[0],
		kind:       rulePlan.Obligation.Relation.Kind,
	}
	ctx.dst = ctx.pickTarget()

	return ctx
}

func (ctx *typedMutantContext) buildEdge(desc *typedDescriptor) *observation.EvidenceEdge {
	fromCalm, toCalm := ctx.src, ctx.dst
	if ctx.rulePlan.Obligation.Relation.Direction == policy.DirectionToSubject {
		fromCalm, toCalm = ctx.dst, ctx.src
	}

	edge := synthEdge(fromCalm, toCalm, ctx.kind)
	if desc.nativeKind != "" {
		edge.NativeKind = desc.nativeKind
	}

	edge.Role = observation.RoleParsedSourceFact
	if len(ctx.rulePlan.Obligation.Roles) > 0 {
		edge.Role = ctx.rulePlan.Obligation.Roles[0]
	}

	return edge
}

func (ctx *typedMutantContext) extraTargetEvidence() (
	extraNodes map[string]observation.ObservedNode, extraBinds map[string][]string,
) {
	dstObsID := synthNodeID(ctx.dst)
	dstFile := "__prove__/" + ctx.dst + "/infra.yaml"
	extraNodes = map[string]observation.ObservedNode{
		dstObsID: {
			ObservedID:    dstObsID,
			Label:         "Resource",
			QualifiedName: ctx.dst,
			FilePath:      dstFile,
			StartLine:     1,
		},
	}
	extraBinds = map[string][]string{dstObsID: {ctx.dst}}

	return extraNodes, extraBinds
}

func (ctx *typedMutantContext) buildTypedContext() *conformance.TypedContext {
	scope := ctx.environments()
	binds := ctx.subjectBindings(&scope)

	var familyMap map[string]observation.FamilyState
	if fam, ok := observation.FamilyForKind(ctx.kind); ok {
		familyMap = map[string]observation.FamilyState{
			fam: {Level: observation.SupportSupported},
		}
	}

	return &conformance.TypedContext{
		Workspace: &workspace.Workspace{
			Environments: scope.envs,
		},
		Bindings: &binding.Loaded{Bindings: binds},
		Families: familyMap,
	}
}

func (ctx *typedMutantContext) descriptor() typedDescriptor {
	switch ctx.kind { //nolint:exhaustive // specialized descriptions for RBAC and SA kinds; all other kinds use fallback
	case observation.KindUsesRuntimeIdentity:
		return typedDescriptor{
			operator:   "SHARE_SERVICE_ACCOUNT",
			desc:       fmt.Sprintf("inject shared runtime identity edge %s -> %s", ctx.src, ctx.dst),
			nativeKind: "USES_RUNTIME_IDENTITY",
		}
	case observation.KindBindingAppliesToPrincipal, observation.KindBindingRefersToRole:
		return typedDescriptor{
			operator:   "GRANT_RBAC_VERB",
			desc:       fmt.Sprintf("inject forbidden RBAC grant edge %s -> %s", ctx.src, ctx.dst),
			nativeKind: "GRANTS",
		}
	default:
		return typedDescriptor{
			operator: "FORBIDDEN_TYPED_RELATION",
			desc:     fmt.Sprintf("inject forbidden %s relation %s -> %s", ctx.kind, ctx.src, ctx.dst),
		}
	}
}

func (ctx *typedMutantContext) environments() typedScope {
	var scope typedScope

	for _, envID := range ctx.rulePlan.Obligation.Scope.Environments {
		if scope.firstEnv == "" {
			scope.firstEnv = envID
		}

		scope.envs = append(scope.envs, workspace.Environment{ID: envID})
	}

	return scope
}

func (ctx *typedMutantContext) subjectBindings(scope *typedScope) []binding.Binding {
	dir := ctx.rulePlan.Obligation.Relation.Direction

	switch {
	case dir == policy.DirectionFromImage:
		return []binding.Binding{{
			ID:              "bind-" + ctx.src,
			ArchitectureRef: ctx.src,
			Match:           []binding.Match{{Kind: binding.MatchImage, Repository: ctx.src}},
		}}
	case scope.firstEnv != "":
		return []binding.Binding{{
			ID:              "bind-" + ctx.src,
			ArchitectureRef: ctx.src,
			Match:           []binding.Match{{Kind: binding.MatchWorkload, Environment: scope.firstEnv, ResourceKind: kindDeployment, Namespace: proveNamespace, Name: ctx.src}},
		}}
	default:
		return []binding.Binding{{
			ID:              "bind-" + ctx.src,
			ArchitectureRef: ctx.src,
			Match:           []binding.Match{{Kind: binding.MatchSourceRoot, Value: "__prove__/" + ctx.src}},
		}}
	}
}

func (ctx *typedMutantContext) pickTarget() string {
	if len(ctx.rulePlan.Obligation.Relation.Target) > 0 {
		return ctx.rulePlan.Obligation.Relation.Target[0]
	}

	for _, id := range ctx.allNodeIDs {
		if id != ctx.src {
			return id
		}
	}

	return ctx.src + "-shared-resource"
}

func effectivePorts(access *policy.EffectiveAccess) []int {
	if len(access.Ports) > 0 {
		return access.Ports
	}

	return []int{proveDefaultPort}
}

func workloadBinding(spec workloadBindingSpec) binding.Binding {
	return binding.Binding{
		ID:              "bind-" + spec.calmID,
		ArchitectureRef: spec.calmID,
		Match: []binding.Match{{
			Kind:         binding.MatchWorkload,
			Environment:  proveEnv,
			ResourceKind: spec.kind,
			Namespace:    proveNamespace,
			Name:         spec.name,
		}},
	}
}
