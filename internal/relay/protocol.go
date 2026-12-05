package relay

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

func uniqueJSON(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var walk func() bool
	walk = func() bool {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		delimiter, ok := token.(json.Delim)
		if !ok {
			return true
		}
		switch delimiter {
		case '{':
			seen := map[string]bool{}
			for decoder.More() {
				name, err := decoder.Token()
				if err != nil {
					return false
				}
				key, ok := name.(string)
				if !ok || seen[key] {
					return false
				}
				seen[key] = true
				if !walk() {
					return false
				}
			}
			end, err := decoder.Token()
			return err == nil && end == json.Delim('}')
		case '[':
			for decoder.More() {
				if !walk() {
					return false
				}
			}
			end, err := decoder.Token()
			return err == nil && end == json.Delim(']')
		default:
			return false
		}
	}
	if !walk() {
		return false
	}
	_, err := decoder.Token()
	return err == io.EOF
}
func stringValue(raw json.RawMessage) (string, bool) {
	var value string
	err := json.Unmarshal(raw, &value)
	return value, err == nil && string(raw) != "null"
}
func boolValue(raw json.RawMessage) (bool, bool) {
	var value bool
	err := json.Unmarshal(raw, &value)
	return value, err == nil && string(raw) != "null"
}
func object(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var value map[string]json.RawMessage
	err := json.Unmarshal(raw, &value)
	return value, err == nil && value != nil
}
func array(raw json.RawMessage) ([]json.RawMessage, bool) {
	var value []json.RawMessage
	err := json.Unmarshal(raw, &value)
	return value, err == nil && value != nil
}
func onlyKeys(value map[string]json.RawMessage, allowed string) bool {
	for key := range value {
		if !strings.Contains(" "+allowed+" ", " "+key+" ") {
			return false
		}
	}
	return true
}
func positiveInteger(raw json.RawMessage) bool {
	var value int64
	return json.Unmarshal(raw, &value) == nil && value > 0
}
func numberValue(raw json.RawMessage) bool {
	var value json.Number
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var data any
	if decoder.Decode(&data) != nil {
		return false
	}
	value, ok := data.(json.Number)
	if !ok {
		return false
	}
	_, err := value.Float64()
	return err == nil
}
func functionDefinition(raw json.RawMessage) bool {
	value, ok := object(raw)
	if !ok || !onlyKeys(value, "name description parameters strict") {
		return false
	}
	name, ok := stringValue(value["name"])
	if !ok || !validName(name) {
		return false
	}
	if description, exists := value["description"]; exists {
		if _, ok := stringValue(description); !ok {
			return false
		}
	}
	if parameters, exists := value["parameters"]; exists {
		if _, ok := object(parameters); !ok {
			return false
		}
	}
	if strict, exists := value["strict"]; exists {
		if _, ok := boolValue(strict); !ok {
			return false
		}
	}
	return true
}
func toolCalls(raw json.RawMessage) bool {
	calls, ok := array(raw)
	if !ok || len(calls) == 0 {
		return false
	}
	for _, call := range calls {
		value, ok := object(call)
		if !ok || !onlyKeys(value, "id type function") {
			return false
		}
		id, ok := stringValue(value["id"])
		if !ok || id == "" {
			return false
		}
		kind, _ := stringValue(value["type"])
		if kind != "function" {
			return false
		}
		function, ok := object(value["function"])
		if !ok || !onlyKeys(function, "name arguments") {
			return false
		}
		name, ok := stringValue(function["name"])
		if !ok || !validName(name) {
			return false
		}
		if _, ok = stringValue(function["arguments"]); !ok {
			return false
		}
	}
	return true
}
func validateRequest(data []byte) (map[string]json.RawMessage, string, bool, string) {
	if !uniqueJSON(data) {
		return nil, "", false, "invalid_request"
	}
	value, ok := object(data)
	if !ok {
		return nil, "", false, "invalid_request"
	}
	if !onlyKeys(value, "model messages stream temperature top_p max_tokens max_completion_tokens n stop presence_penalty frequency_penalty seed logit_bias logprobs top_logprobs user tools tool_choice parallel_tool_calls response_format stream_options") {
		return nil, "", false, "unsupported_field"
	}
	alias, ok := stringValue(value["model"])
	if !ok || !validAlias(alias) {
		return nil, "", false, "invalid_request"
	}
	stream := false
	if raw, exists := value["stream"]; exists {
		stream, ok = boolValue(raw)
		if !ok {
			return nil, alias, false, "invalid_request"
		}
	}
	messages, ok := array(value["messages"])
	if !ok || len(messages) == 0 {
		return nil, alias, stream, "invalid_request"
	}
	for _, raw := range messages {
		message, ok := object(raw)
		if !ok || !onlyKeys(message, "role content name tool_calls tool_call_id") {
			return nil, alias, stream, "unsupported_field"
		}
		role, _ := stringValue(message["role"])
		if !strings.Contains(" system developer user assistant tool ", " "+role+" ") || role == "" {
			return nil, alias, stream, "invalid_request"
		}
		_, text := stringValue(message["content"])
		calls, hasCalls := message["tool_calls"]
		if !text && !(role == "assistant" && string(message["content"]) == "null" && hasCalls) {
			return nil, alias, stream, "invalid_request"
		}
		if hasCalls && (role != "assistant" || !toolCalls(calls)) {
			return nil, alias, stream, "invalid_request"
		}
		if name, exists := message["name"]; exists {
			if value, ok := stringValue(name); !ok || !validName(value) {
				return nil, alias, stream, "invalid_request"
			}
		}
		if role == "tool" {
			id, ok := stringValue(message["tool_call_id"])
			if !ok || id == "" {
				return nil, alias, stream, "invalid_request"
			}
		} else if _, exists := message["tool_call_id"]; exists {
			return nil, alias, stream, "invalid_request"
		}
	}
	for key, raw := range value {
		valid := true
		switch key {
		case "temperature", "top_p", "presence_penalty", "frequency_penalty":
			valid = numberValue(raw)
		case "max_tokens", "max_completion_tokens", "n":
			valid = positiveInteger(raw)
		case "seed", "top_logprobs":
			var number int64
			valid = json.Unmarshal(raw, &number) == nil && string(raw) != "null"
			if key == "top_logprobs" {
				valid = valid && number >= 0
			}
		case "logprobs", "parallel_tool_calls":
			_, valid = boolValue(raw)
		case "user":
			_, valid = stringValue(raw)
		case "stop":
			if _, valid = stringValue(raw); !valid {
				list, ok := array(raw)
				valid = ok
				for _, item := range list {
					if _, ok = stringValue(item); !ok {
						valid = false
					}
				}
			}
		case "logit_bias":
			members, ok := object(raw)
			valid = ok
			for _, item := range members {
				if !numberValue(item) {
					valid = false
				}
			}
		case "tools":
			tools, ok := array(raw)
			valid = ok
			for _, tool := range tools {
				entry, ok := object(tool)
				kind, _ := stringValue(entry["type"])
				if !ok || !onlyKeys(entry, "type function") || kind != "function" || !functionDefinition(entry["function"]) {
					valid = false
				}
			}
		case "tool_choice":
			choice, ok := stringValue(raw)
			valid = ok && (choice == "auto" || choice == "none" || choice == "required")
			if !ok {
				entry, ok := object(raw)
				kind, _ := stringValue(entry["type"])
				function, functionOK := object(entry["function"])
				name, nameOK := stringValue(function["name"])
				valid = ok && onlyKeys(entry, "type function") && kind == "function" && functionOK && onlyKeys(function, "name") && nameOK && validName(name)
			}
		case "response_format":
			entry, ok := object(raw)
			kind, _ := stringValue(entry["type"])
			valid = ok && onlyKeys(entry, "type json_schema") && (kind == "text" || kind == "json_object" || kind == "json_schema")
			if kind == "json_schema" {
				schema, ok := object(entry["json_schema"])
				name, nameOK := stringValue(schema["name"])
				_, schemaOK := object(schema["schema"])
				valid = valid && ok && onlyKeys(schema, "name description strict schema") && nameOK && validName(name) && schemaOK
				if raw, exists := schema["strict"]; exists {
					_, ok := boolValue(raw)
					valid = valid && ok
				}
			} else if _, exists := entry["json_schema"]; exists {
				valid = false
			}
		case "stream_options":
			options, ok := object(raw)
			valid = stream && ok && onlyKeys(options, "include_usage")
			if include, exists := options["include_usage"]; exists {
				_, ok = boolValue(include)
				valid = valid && ok
			}
		}
		if !valid {
			return nil, alias, stream, "invalid_request"
		}
	}
	return value, alias, stream, ""
}
func usageFrom(value map[string]json.RawMessage) Usage {
	usage, ok := object(value["usage"])
	if !ok {
		return Usage{}
	}
	parse := func(raw json.RawMessage) *int64 {
		var number int64
		if json.Unmarshal(raw, &number) != nil || string(raw) == "null" || len(raw) == 0 || number < 0 {
			return nil
		}
		return &number
	}
	return Usage{Prompt: parse(usage["prompt_tokens"]), Completion: parse(usage["completion_tokens"]), Total: parse(usage["total_tokens"])}
}

// Endpoint contracts share one gateway lifecycle; the value selects the
// request validator, upstream path, response validator and usage parser.
// endpointVideo is a management-plane capability only: it has no gateway
// contract, and the gateway's existing kind checks reject video aliases
// for every endpoint (model_not_chat / model_not_embeddings).
const (
	endpointChat       = "chat"
	endpointEmbeddings = "embeddings"
	endpointVideo      = "video"
	endpointSpeech     = "speech"
)

// embeddingsRequestFields is the single owner of the embeddings request
// whitelist: request validation and the bounded admission rule share this one
// constant so the accepted field set cannot diverge between them.
const embeddingsRequestFields = "model input dimensions encoding_format user"

// endpointContract is the explicit endpoint interface. contractFor is the one
// owner of every per-endpoint seam: request validation, the bounded admission
// rule, the output-token reserve, upstream path, response validator, usage
// parser and the capability mismatch code. The gateway handler selects a
// contract once at the entry route and passes it down; admission, capability
// checks and the transport loop use the descriptor instead of re-deriving
// policy from the model kind.
type endpointContract struct {
	// validateRequestBody enforces the endpoint request contract and reports
	// whether streaming applies (always false for embeddings), the rejection
	// code, and the request field the rejection localises (empty when the
	// rejection is not attributable to one field).
	validateRequestBody func(data []byte) (map[string]json.RawMessage, string, bool, string, string)
	// boundedInput judges a bounded admission against the endpoint's request
	// rule; maximumOutput is chat's trusted output bound, ignored by
	// embeddings.
	boundedInput func(payload map[string]json.RawMessage, maximumOutput int64) bool
	// reserveOutput is the output-token admission reserve for one price.
	// Embeddings never produce output tokens, so they reserve nothing.
	reserveOutput func(output int64) int64
	// path is the upstream route this endpoint posts to.
	path string
	// validateResponse judges non-stream upstream conformance; the raw bytes
	// are forwarded unchanged when it accepts.
	validateResponse func(data []byte, payload map[string]json.RawMessage) (map[string]json.RawMessage, bool)
	// parseUsage interprets the endpoint's usage object.
	parseUsage func(value map[string]json.RawMessage) Usage
	// kindMismatch is the local rejection code returned when a model's kind
	// does not match this endpoint.
	kindMismatch string
}

// chatRequestBody adapts the chat validator to the contract's field-carrying
// signature. The chat endpoint keeps its historical rejection set and does not
// localise a field in this version, so param is always empty.
func chatRequestBody(data []byte) (map[string]json.RawMessage, string, bool, string, string) {
	payload, alias, stream, code := validateRequest(data)
	return payload, alias, stream, code, ""
}

// contractFor returns the contract owning a gateway route. Routes only pass
// endpointChat or endpointEmbeddings; anything else is handled by the chat
// contract, which preserves the historical behavior of every non-embeddings
// entry point.
func contractFor(endpoint string) endpointContract {
	switch endpoint {
	case endpointEmbeddings:
		return endpointContract{
			validateRequestBody: func(data []byte) (map[string]json.RawMessage, string, bool, string, string) {
				payload, alias, code, param := validateEmbeddingsRequest(data)
				return payload, alias, false, code, param
			},
			boundedInput: func(payload map[string]json.RawMessage, _ int64) bool {
				// Bounded embeddings carry no output cap parameter, so the
				// explicit field whitelist is the whole bounded rule.
				return onlyKeys(payload, embeddingsRequestFields)
			},
			reserveOutput:    func(int64) int64 { return 0 },
			path:             "/embeddings",
			validateResponse: validateEmbeddingsResponse,
			parseUsage:       embeddingsUsageFrom,
			kindMismatch:     "model_not_embeddings",
		}
	default:
		return endpointContract{
			validateRequestBody: chatRequestBody,
			boundedInput:        boundedPayload,
			reserveOutput:       func(output int64) int64 { return output },
			path:                "/chat/completions",
			validateResponse: func(data []byte, _ map[string]json.RawMessage) (map[string]json.RawMessage, bool) {
				return validResponse(data, false)
			},
			parseUsage:   usageFrom,
			kindMismatch: "model_not_chat",
		}
	}
}

// validateEmbeddingsRequest enforces the explicit v1 whitelist: model, input,
// dimensions, encoding_format (float only) and user. Anything else is a local
// rejection; the request never reaches an upstream. The fourth result localises
// rejections caused by input (missing, null, empty, wrong element type or token
// arrays) to the "input" field; other rejections return an empty field.
func validateEmbeddingsRequest(data []byte) (map[string]json.RawMessage, string, string, string) {
	if !uniqueJSON(data) {
		return nil, "", "invalid_request", ""
	}
	value, ok := object(data)
	if !ok {
		return nil, "", "invalid_request", ""
	}
	if !onlyKeys(value, embeddingsRequestFields) {
		return nil, "", "unsupported_field", ""
	}
	alias, ok := stringValue(value["model"])
	if !ok || !validAlias(alias) {
		return nil, "", "invalid_request", ""
	}
	raw, exists := value["input"]
	if !exists {
		return nil, alias, "invalid_request", "input"
	}
	if text, valid := stringValue(raw); valid {
		if text == "" {
			return nil, alias, "invalid_request", "input"
		}
	} else {
		// Token arrays (nested arrays) fail the string element check below,
		// which is the OpenAI-compatible boundary this gateway forwards.
		items, isArray := array(raw)
		if !isArray || len(items) == 0 {
			return nil, alias, "invalid_request", "input"
		}
		for _, item := range items {
			if _, isString := stringValue(item); !isString {
				return nil, alias, "invalid_request", "input"
			}
		}
	}
	if dimensions, exists := value["dimensions"]; exists && !positiveInteger(dimensions) {
		return nil, alias, "invalid_request", ""
	}
	if format, exists := value["encoding_format"]; exists {
		encoding, valid := stringValue(format)
		if !valid || encoding != "float" {
			return nil, alias, "invalid_request", ""
		}
	}
	if owner, exists := value["user"]; exists {
		if _, valid := stringValue(owner); !valid {
			return nil, alias, "invalid_request", ""
		}
	}
	return value, alias, "", ""
}

func embeddingInputCount(payload map[string]json.RawMessage) int {
	if _, ok := stringValue(payload["input"]); ok {
		return 1
	}
	items, ok := array(payload["input"])
	if !ok {
		return 0
	}
	return len(items)
}

// validateEmbeddingsResponse judges upstream conformance only; the raw bytes
// are forwarded unchanged. data must have one entry per input, each entry's
// index must equal its position and every embedding must be a nonempty number
// array. usage stays lenient: a missing or malformed usage object is an
// unknown-usage case, not a protocol error.
func validateEmbeddingsResponse(data []byte, payload map[string]json.RawMessage) (map[string]json.RawMessage, bool) {
	if !uniqueJSON(data) {
		return nil, false
	}
	value, ok := object(data)
	if !ok {
		return nil, false
	}
	if _, exists := value["error"]; exists {
		return nil, false
	}
	entries, ok := array(value["data"])
	if !ok || len(entries) == 0 || len(entries) != embeddingInputCount(payload) {
		return nil, false
	}
	for index, raw := range entries {
		entry, ok := object(raw)
		if !ok {
			return nil, false
		}
		var position int64
		if len(entry["index"]) == 0 || string(entry["index"]) == "null" || json.Unmarshal(entry["index"], &position) != nil || position != int64(index) {
			return nil, false
		}
		vector, ok := array(entry["embedding"])
		if !ok || len(vector) == 0 {
			return nil, false
		}
		for _, element := range vector {
			if !numberValue(element) {
				return nil, false
			}
		}
	}
	return value, true
}

// embeddingsUsageFrom interprets usage for the embeddings contract. Output
// tokens never exist there: when a usage object is present at all, a missing
// completion_tokens is known zero (non-nil pointer), not unknown. With no
// usage object everything stays unknown and follows the pending/reconciliation
// path unchanged.
func embeddingsUsageFrom(value map[string]json.RawMessage) Usage {
	usage := usageFrom(value)
	if usage.Completion == nil {
		if _, ok := object(value["usage"]); ok {
			zero := int64(0)
			usage.Completion = &zero
		}
	}
	return usage
}
func validResponse(data []byte, stream bool) (map[string]json.RawMessage, bool) {
	if !uniqueJSON(data) {
		return nil, false
	}
	value, ok := object(data)
	if !ok {
		return nil, false
	}
	if _, exists := value["error"]; exists {
		return nil, false
	}
	choices, ok := array(value["choices"])
	if !ok || !stream && len(choices) == 0 {
		return nil, false
	}
	if stream && len(choices) == 0 {
		if _, ok := object(value["usage"]); !ok {
			return nil, false
		}
	}
	for _, raw := range choices {
		choice, ok := object(raw)
		if !ok {
			return nil, false
		}
		field := "message"
		if stream {
			field = "delta"
		}
		if _, ok := object(choice[field]); !ok {
			return nil, false
		}
		message, _ := object(choice[field])
		if content, exists := message["content"]; exists && string(content) != "null" {
			if _, ok := stringValue(content); !ok {
				return nil, false
			}
		}
		if !stream {
			role, _ := stringValue(message["role"])
			_, text := stringValue(message["content"])
			calls, tools := message["tool_calls"]
			refusal, refusalOK := stringValue(message["refusal"])
			if role != "assistant" || !text && !(tools && toolCalls(calls)) && !(refusalOK && refusal != "") || tools && !toolCalls(calls) {
				return nil, false
			}
		}
	}
	return value, true
}
