// Package validation identifies entry errors that clients can correct.
package validation

// Error is a public explanation for an invalid record. Use fixed messages
// only. Never include submitted values, driver errors or other diagnostics.
type Error string

// Error returns the explanation safe to send to the client.
func (e Error) Error() string { return string(e) }
