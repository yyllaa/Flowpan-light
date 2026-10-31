package p115

import "fmt"

// HTTPStatusError preserves the existing error text while exposing a status to
// callers that implement their own bounded, read-only recovery policy.
type HTTPStatusError struct {
	StatusCode int
	Message    string
}

func (e *HTTPStatusError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("HTTP %d", e.StatusCode)
}
func (e *HTTPStatusError) HTTPStatus() int   { return e.StatusCode }
func (e *downloadHTTPError) HTTPStatus() int { return e.StatusCode }
