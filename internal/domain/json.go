package domain

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"unicode/utf8"
)

const MaxDocumentBytes = 8 << 20
const MaxJSONDepth = 128
const MaxJSONNodes = 100_000

// Parse rejects information-losing JSON before schema or typed decoding occurs.
func Parse(data []byte) (any, error) {
	if len(data) > MaxDocumentBytes || !utf8.Valid(data) || !validEscapes(data) {
		return nil, Fail("SCHEMA_INVALID", "The JSON encoding or document size is invalid.")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	nodes := 0
	var parse func(int) (any, error)
	parse = func(depth int) (any, error) {
		nodes++
		if depth > MaxJSONDepth || nodes > MaxJSONNodes {
			return nil, Fail("SCHEMA_INVALID", "JSON resource limits were exceeded.")
		}
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		if delimiter, ok := token.(json.Delim); ok {
			switch delimiter {
			case '{':
				object := make(map[string]any)
				for decoder.More() {
					keyToken, err := decoder.Token()
					if err != nil {
						return nil, err
					}
					key, ok := keyToken.(string)
					if !ok {
						return nil, io.ErrUnexpectedEOF
					}
					if _, duplicate := object[key]; duplicate {
						return nil, Fail("SCHEMA_INVALID", "Duplicate JSON object members are not allowed.")
					}
					value, err := parse(depth + 1)
					if err != nil {
						return nil, err
					}
					object[key] = value
				}
				if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
					return nil, io.ErrUnexpectedEOF
				}
				return object, nil
			case '[':
				values := []any{}
				for decoder.More() {
					value, err := parse(depth + 1)
					if err != nil {
						return nil, err
					}
					values = append(values, value)
				}
				if end, err := decoder.Token(); err != nil || end != json.Delim(']') {
					return nil, io.ErrUnexpectedEOF
				}
				return values, nil
			default:
				return nil, io.ErrUnexpectedEOF
			}
		}
		return token, nil
	}
	value, err := parse(0)
	if err != nil {
		return nil, Fail("SCHEMA_INVALID", "Malformed JSON or duplicate object members.")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, Fail("SCHEMA_INVALID", "Exactly one JSON value is required.")
	}
	return value, nil
}

func validEscapes(data []byte) bool {
	quoted := false
	for i := 0; i < len(data); i++ {
		if data[i] == '"' {
			quoted = !quoted
			continue
		}
		if !quoted || data[i] != '\\' {
			continue
		}
		i++
		if i >= len(data) {
			return false
		}
		if data[i] != 'u' {
			continue
		}
		if i+4 >= len(data) {
			return false
		}
		value, err := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if value >= 0xdc00 && value <= 0xdfff {
			return false
		}
		if value >= 0xd800 && value <= 0xdbff {
			if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return !quoted
}
