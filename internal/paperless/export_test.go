package paperless

import "time"

// Test hooks for the external paperless_test package.

// Limits are a Client's caps and time limits. Tests lower them, so that an
// answer past a cap, or a request past its time, stays small and quick.
type Limits struct {
	// ListBytes, DetailBytes, and SlimDetailBytes cap the listings and a
	// detail with and without its text, and TextBytes caps the text.
	ListBytes, DetailBytes, SlimDetailBytes int64
	TextBytes                               int
	// ListTime, DetailTime, and DownloadTime bound each kind of request.
	ListTime, DetailTime, DownloadTime time.Duration
}

// DefaultLimits returns the limits that New gives every Client.
func DefaultLimits() Limits {
	l := defaultLimits
	return Limits{
		ListBytes: l.list, DetailBytes: l.detail, SlimDetailBytes: l.slimDetail, TextBytes: l.text,
		ListTime: l.listTime, DetailTime: l.detailTime, DownloadTime: l.downloadTime,
	}
}

// SetLimits gives c the limits l. Call it before c sends anything.
func SetLimits(c *Client, l Limits) {
	c.limits = limits{
		list: l.ListBytes, detail: l.DetailBytes, slimDetail: l.SlimDetailBytes, text: l.TextBytes,
		listTime: l.ListTime, detailTime: l.DetailTime, downloadTime: l.DownloadTime,
	}
}
