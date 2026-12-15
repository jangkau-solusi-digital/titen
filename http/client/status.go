package client

import (
	"errors"
	"io"
	"net/http"
	"strconv"
)

// maxErrorBody is how much of a non-2xx body CheckStatus keeps.
const maxErrorBody = 4 << 10

// errNilResponse is what CheckStatus returns for a nil response.
var errNilResponse = errors.New("http client: nil response")

// StatusError is a non-2xx response turned into an error by CheckStatus.
type StatusError struct {
	// Body is the start of the response body (at most 4 KiB). It is not part of Error(), because bodies can carry
	// PII; log it deliberately if you need it.
	Body string

	// StatusCode is the response's HTTP status code.
	StatusCode int
}

// Error implements error. It holds the status only, never the body.
func (e *StatusError) Error() string {
	return "http client: unexpected status " + strconv.Itoa(e.StatusCode) + " " + http.StatusText(e.StatusCode)
}

// CheckStatus returns nil for a 2xx response and a *StatusError otherwise, holding the status code and the first
// 4 KiB of the body (which it consumes). The caller still closes resp.Body.
//
//	resp, err := client.Do(req)
//	if err != nil { return err }
//	defer resp.Body.Close()
//	if err := client.CheckStatus(resp); err != nil { return err }
func CheckStatus(resp *http.Response) error {
	if resp == nil {
		return errNilResponse
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}

	se := &StatusError{StatusCode: resp.StatusCode}
	if resp.Body != nil {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		se.Body = string(b)
	}

	return se
}
