package envelope

import (
	"encoding/json"
	"net/http"
)

// Error is one entry of the errors array.
type Error struct {
	// Key names what the error is about: a request field ("email"), a readiness check ("postgres"), ...
	Key string `json:"key"`

	// Message says what is wrong with it, in client-safe words.
	Message string `json:"message"`
}

// Body is the response body before it is encoded: nil Data and Errors become {} and [].
type Body struct {
	Data    any
	Message string
	Errors  []Error
}

// wire fixes the JSON key order: message, data, errors.
type wire struct {
	Message string  `json:"message"`
	Data    any     `json:"data"`
	Errors  []Error `json:"errors"`
}

// Marshal encodes the body, with nil data as {} and nil errors as [], so clients never have to check for null.
func Marshal(message string, data any, errs []Error) ([]byte, error) {
	return json.Marshal(body(message, data, errs))
}

// Write writes b as JSON with the given status.
func Write(w http.ResponseWriter, code int, b Body) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)

	_ = json.NewEncoder(w).Encode(body(b.Message, b.Data, b.Errors))
}

// body fills in the defaults for nil data and errors.
func body(message string, data any, errs []Error) wire {
	if data == nil {
		data = struct{}{}
	}

	if errs == nil {
		errs = []Error{}
	}

	return wire{Message: message, Data: data, Errors: errs}
}
