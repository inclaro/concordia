// Package strictjson rejects ambiguous JSON object keys.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

// maxDepth matches encoding/json's nesting limit, including when Token is used.
const maxDepth = 10000

// Object reads exactly one object. Keys must match allowed exactly; nil permits
// any key. Duplicate keys at every depth are rejected. Returned values refer to data.
func Object(data []byte, allowed []string) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	token, err := dec.Token()
	if err != nil {
		return nil, err
	}

	if token != json.Delim('{') {
		return nil, errors.New("strictjson: expected an object")
	}

	fields := make(map[string]json.RawMessage)

	for dec.More() {
		key, err := memberKey(dec, fields, allowed)
		if err != nil {
			return nil, err
		}

		start := dec.InputOffset()
		if err := checkValue(dec, 1); err != nil {
			return nil, err
		}

		fields[key] = bytes.TrimLeft(data[start:dec.InputOffset()], ": \t\r\n")
	}

	if _, err := dec.Token(); err != nil {
		return nil, err
	}

	if err := end(dec); err != nil {
		return nil, err
	}

	return fields, nil
}

func memberKey(dec *json.Decoder, fields map[string]json.RawMessage, allowed []string) (string, error) {
	key, err := objectKey(dec)
	if err != nil {
		return "", err
	}

	if _, exists := fields[key]; exists {
		return "", fmt.Errorf("strictjson: duplicate key %q", key)
	}

	if allowed != nil && !slices.Contains(allowed, key) {
		return "", fmt.Errorf("strictjson: unknown key %q", key)
	}

	return key, nil
}

// Check validates exactly one JSON value and rejects duplicate keys at every depth.
func Check(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	if err := checkValue(dec, 0); err != nil {
		return err
	}

	return end(dec)
}

func checkValue(dec *json.Decoder, depth int) error {
	token, err := dec.Token()
	if err != nil {
		return err
	}

	delim, container := token.(json.Delim)
	if !container {
		return nil
	}

	if depth == maxDepth {
		return errors.New("strictjson: exceeded maximum depth")
	}

	if delim == '{' {
		return checkObject(dec, depth+1)
	}

	for dec.More() {
		if err := checkValue(dec, depth+1); err != nil {
			return err
		}
	}

	_, err = dec.Token()

	return err
}

func checkObject(dec *json.Decoder, depth int) error {
	seen := make(map[string]struct{})

	for dec.More() {
		key, err := objectKey(dec)
		if err != nil {
			return err
		}

		if _, exists := seen[key]; exists {
			return fmt.Errorf("strictjson: duplicate key %q", key)
		}

		seen[key] = struct{}{}

		if err := checkValue(dec, depth); err != nil {
			return err
		}
	}

	_, err := dec.Token()

	return err
}

func objectKey(dec *json.Decoder) (string, error) {
	token, err := dec.Token()
	if err != nil {
		return "", err
	}

	key, ok := token.(string)
	if !ok {
		return "", errors.New("strictjson: expected an object key")
	}

	return key, nil
}

func end(dec *json.Decoder) error {
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("strictjson: trailing data")
	}

	return nil
}
