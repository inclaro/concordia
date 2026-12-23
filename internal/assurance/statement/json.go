package statement

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/inclaro/concordia/internal/strictjson"
)

const predicateKey = "predicate"

func readDocument(data []byte) (map[string]json.RawMessage, Form, error) {
	fields, err := strictjson.Object(data, nil)
	if err != nil {
		return nil, "", fmt.Errorf("not valid JSON: %w", jsonProblem(err))
	}

	payload, form, err := unpack(fields)
	if err != nil {
		return nil, "", err
	}

	if form == FormStatement {
		return fields, form, nil
	}

	fields, err = strictjson.Object(payload, []string{"_type", "subject", "predicateType", predicateKey})
	if err != nil {
		return nil, "", fmt.Errorf("the statement is not valid: %w", jsonProblem(err))
	}

	return fields, form, nil
}

func unpack(fields map[string]json.RawMessage) ([]byte, Form, error) {
	var mediaType string
	if raw := fields["mediaType"]; raw != nil {
		if err := json.Unmarshal(raw, &mediaType); err != nil {
			return nil, "", err
		}
	}

	isBundle := fields["dsseEnvelope"] != nil || strings.HasPrefix(mediaType, bundleMediaPrefix)
	switch {
	case isBundle:
		payload, err := bundlePayload(fields["dsseEnvelope"])
		return payload, FormBundle, err
	case fields["payloadType"] != nil || fields["payload"] != nil:
		payload, err := decodeEnvelope(fields)
		return payload, FormEnvelope, err
	case fields["_type"] != nil:
		return nil, FormStatement, nil
	default:
		return nil, "", errors.New("not an in-toto statement, a DSSE envelope, or a Sigstore bundle")
	}
}

func bundlePayload(raw json.RawMessage) ([]byte, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, errors.New("the Sigstore bundle holds no DSSE envelope, so it is not an attestation")
	}

	return readEnvelope(raw)
}

func readEnvelope(data []byte) ([]byte, error) {
	fields, err := strictjson.Object(data, []string{"payloadType", "payload", "signatures"})
	if err != nil {
		return nil, err
	}

	return decodeEnvelope(fields)
}

func decodeEnvelope(fields map[string]json.RawMessage) ([]byte, error) {
	var env envelope
	if err := decodeMembers(fields, map[string]any{
		"payloadType": &env.PayloadType, "payload": &env.Payload, "signatures": &env.Signatures,
	}); err != nil {
		return nil, err
	}

	return envelopePayload(&env)
}

// decodeMembers never lets encoding/json match a member name without case.
func decodeMembers(fields map[string]json.RawMessage, targets map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		target, known := targets[key]
		if !known {
			return fmt.Errorf("strictjson: unknown key %q", key)
		}

		value := fields[key]
		if raw, ok := target.(*json.RawMessage); ok {
			*raw = value
			continue
		}

		if err := json.Unmarshal(value, target); err != nil {
			return err
		}
	}

	return nil
}
