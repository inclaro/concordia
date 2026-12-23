package observation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"

	"github.com/inclaro/concordia/internal/diag"
)

// Client is the port to codebase-memory-mcp (CBM). Tests plug in a FakeClient
// or a ReplayClient.
//
// Call gives the JSON body of the tool result. It gives a *diag.Error
// (CO-OBS-001, CO-OBS-002 or CO-OBS-003) when the call fails. Each caller
// decodes the body into its own struct.
type Client interface {
	Call(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error)
	// Version gives the version text of the executable, for example `0.12.1`.
	Version(ctx context.Context) (string, error)
}

var versionPattern = regexp.MustCompile(`codebase-memory-mcp (\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)`)

// ParseVersion reads the output of `codebase-memory-mcp --version`. The bool
// is false when no version is found.
func ParseVersion(text string) (string, bool) {
	m := versionPattern.FindStringSubmatch(text)
	if m == nil {
		return "", false
	}

	return m[1], true
}

// VersionSupport says how well a CBM build is supported.
type VersionSupport string

// Version support values.
const (
	VersionSupported VersionSupport = "supported"
	VersionDegraded  VersionSupport = "degraded"
)

var semverPrefix = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)`)

const (
	supportedMajor    = 0
	minSupportedMinor = 12
	maxSupportedMinor = 13
)

// BuildAssessment is the decision about one CBM build.
type BuildAssessment struct {
	// Profile is the capability profile that applies to this build and the
	// adapter schema. It is nil when no profile applies.
	Profile *CapabilityProfile
	Support VersionSupport
	// Probed is true when Profile was selected as a compatible floor profile for
	// a newer supported 0.12.x/0.13.x build and verified live against the graph
	// schema rather than matching an exact version pin.
	Probed bool
}

const (
	paramVersion = "version"
	propObjKey   = "obj_key"
)

// AssessBuild decides what evidence a CBM build may supply:
//
//   - A build with an exact capability profile is supported, whatever its version number.
//   - A 0.12.x (patch >= 1) or 0.13.x build without an exact profile uses the highest
//     compatible embedded floor profile in the same minor series (`Probed: true`),
//     verified live against the connected graph schema by VerifyProfile.
//   - Without a profile, `0.12.0` is supported (the code families only: every
//     infrastructure family is unsupported, see NoProfileFamilies).
//   - Without a profile, above `0.13` and below `1.0` is degraded (CO-OBS-004 warning).
//   - All other versions give CO-OBS-004 (exit 5).
func AssessBuild(version string) (BuildAssessment, []diag.Diagnostic, error) {
	if profile, ok := ProfileFor(version, AdapterSchema); ok {
		return BuildAssessment{Support: VersionSupported, Profile: profile}, nil, nil
	}

	if profile, ok := CompatibleProfileFor(version, AdapterSchema); ok {
		return BuildAssessment{Support: VersionSupported, Profile: profile, Probed: true}, nil, nil
	}

	ver := buildVersion{text: version}
	if assessment, diags, ok := ver.assessUnprofiled(); ok {
		return assessment, diags, nil
	}

	return BuildAssessment{}, nil, diag.Fail(diag.OBS004, diag.Params{paramVersion: version})
}

type buildVersion struct {
	text string
}

func (v buildVersion) assessUnprofiled() (BuildAssessment, []diag.Diagnostic, bool) {
	major, minor, ok := v.parseMajorMinor()
	if !ok || major != supportedMajor {
		return BuildAssessment{}, nil, false
	}

	if minor >= minSupportedMinor && minor <= maxSupportedMinor {
		return BuildAssessment{Support: VersionSupported}, nil, true
	}

	if minor > maxSupportedMinor {
		warn := diag.New(diag.OBS004, diag.Params{paramVersion: v.text}, diag.WithSeverity(diag.SeverityWarning))

		return BuildAssessment{Support: VersionDegraded}, []diag.Diagnostic{warn}, true
	}

	return BuildAssessment{}, nil, false
}

func (v buildVersion) parseMajorMinor() (major, minor int, ok bool) {
	match := semverPrefix.FindStringSubmatch(v.text)
	if match == nil {
		return 0, 0, false
	}

	major, majorErr := strconv.Atoi(match[1])
	minor, minorErr := strconv.Atoi(match[2])

	if majorErr != nil || minorErr != nil {
		return 0, 0, false
	}

	return major, minor, true
}

// decode reads a JSON body into v. Numbers that are decoded into an `any`
// keep their text (json.Number).
func decode(tool string, raw json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	if err := dec.Decode(v); err != nil {
		return diag.Fail(diag.OBS001, diag.Detail(fmt.Sprintf("%s: unexpected response: %v", tool, err)))
	}

	return nil
}

// Decode reads the body of a Client.Call result into a value of type T.
// A body that does not fit gives CO-OBS-001.
func Decode[T any](tool string, raw json.RawMessage) (T, error) { //nolint:ireturn // T is the caller's result type, not an interface.
	var out T

	err := decode(tool, raw, &out)

	return out, err
}

// CallAs calls a tool and decodes the body into a value of type T.
func CallAs[T any](ctx context.Context, c Client, tool string, args map[string]any) (T, error) { //nolint:ireturn // T is the caller's result type, not an interface.
	var zero T

	raw, err := c.Call(ctx, tool, args)
	if err != nil {
		return zero, err
	}

	return Decode[T](tool, raw)
}
