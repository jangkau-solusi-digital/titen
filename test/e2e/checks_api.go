package main

import (
	"encoding/json"
)

// checkResponses asserts what clients see: error bodies answered from titen errs codes.
func checkResponses(r *report, t *traffic) {
	const g = "Responses (HTTP API)"

	var body struct {
		Data    map[string]string `json:"data"`
		Message string            `json:"message"`
	}
	err := json.Unmarshal(t.soldOutBody, &body)

	r.check(g, "errs: a custom code answers with its status, safe message and data.code",
		err == nil && t.soldOutStatus == 409 && body.Data["code"] == "ORDER_SOLD_OUT" &&
			body.Message == "this item is sold out" && len(body.Data) == 1,
		"status %d, message %q, data %v", t.soldOutStatus, body.Message, body.Data)
}
