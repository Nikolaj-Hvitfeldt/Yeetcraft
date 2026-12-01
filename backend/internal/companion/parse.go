package companion

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

// ParseBatch decodes and structurally validates a request body. It enforces the
// envelope rules in CONTRACT.md: one JSON document, depth <= 16, the request JSON
// Schema (additionalProperties false everywhere, patterns, bounds), schemaVersion,
// batchId, and event-count limits. Per-event semantic checks are separate
// (see ValidateEventSemantics).
func ParseBatch(body []byte) (Batch, error) {
	tree, err := decodeSingleDocument(body)
	if err != nil {
		return Batch{}, err
	}

	batch, err := validateEnvelope(tree)
	if err != nil {
		return Batch{}, err
	}

	digest := sha256.Sum256(body)
	batch.BodySHA256 = hex.EncodeToString(digest[:])

	return batch, nil
}

// object preserves nothing about key order; duplicate keys are rejected while decoding.
type object map[string]any

func decodeSingleDocument(body []byte) (any, error) {
	if !utf8.Valid(body) {
		return nil, &EnvelopeError{Code: CodeInvalidJSON, Message: "Request body is not valid UTF-8 JSON"}
	}

	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()

	value, err := decodeValue(decoder, 0)
	if err != nil {
		return nil, err
	}

	if hasNonWhitespace(body[decoder.InputOffset():]) {
		return nil, &EnvelopeError{Code: CodeTrailingJSON, Message: "Request body contains bytes after the first JSON value"}
	}

	return value, nil
}

func decodeValue(decoder *json.Decoder, depth int) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, invalidJSON(err)
	}

	delimiter, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		return token, nil
	}

	switch delimiter {
	case '{':
		if depth+1 > MaxJSONDepth {
			return nil, depthExceeded()
		}
		return decodeObject(decoder, depth+1)
	case '[':
		if depth+1 > MaxJSONDepth {
			return nil, depthExceeded()
		}
		return decodeArray(decoder, depth+1)
	default:
		return nil, &EnvelopeError{Code: CodeInvalidJSON, Message: "Request body is not valid JSON"}
	}
}

func decodeObject(decoder *json.Decoder, depth int) (any, error) {
	result := object{}
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, invalidJSON(err)
		}

		key, isString := keyToken.(string)
		if !isString {
			return nil, &EnvelopeError{Code: CodeInvalidJSON, Message: "Request body is not valid JSON"}
		}

		value, err := decodeValue(decoder, depth)
		if err != nil {
			return nil, err
		}

		if _, duplicate := result[key]; duplicate {
			return nil, schemaFailure(fmt.Sprintf("duplicate object key %q", key))
		}
		result[key] = value
	}

	if _, err := decoder.Token(); err != nil {
		return nil, invalidJSON(err)
	}

	return result, nil
}

func decodeArray(decoder *json.Decoder, depth int) (any, error) {
	result := make([]any, 0)
	for decoder.More() {
		value, err := decodeValue(decoder, depth)
		if err != nil {
			return nil, err
		}
		result = append(result, value)
	}

	if _, err := decoder.Token(); err != nil {
		return nil, invalidJSON(err)
	}

	return result, nil
}

func invalidJSON(err error) error {
	var envelopeError *EnvelopeError
	if errors.As(err, &envelopeError) {
		return err
	}
	if errors.Is(err, io.EOF) {
		return &EnvelopeError{Code: CodeInvalidJSON, Message: "Request body is not valid JSON"}
	}
	return &EnvelopeError{Code: CodeInvalidJSON, Message: "Request body is not valid JSON"}
}

func depthExceeded() error {
	return &EnvelopeError{
		Code:    CodeJSONDepthExceeded,
		Message: fmt.Sprintf("Request JSON exceeds the maximum nesting depth of %d", MaxJSONDepth),
	}
}

func schemaFailure(detail string) error {
	message := "Request body failed companion ingest JSON Schema validation"
	if detail != "" {
		message += ": " + detail
	}
	if len(message) > 256 {
		message = message[:256]
	}
	return &EnvelopeError{Code: CodeSchemaValidationFailed, Message: message}
}

func hasNonWhitespace(remaining []byte) bool {
	for _, character := range remaining {
		switch character {
		case ' ', '\t', '\n', '\r':
			continue
		default:
			return true
		}
	}
	return false
}
