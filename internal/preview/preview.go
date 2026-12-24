// Package preview requests disposable JPEG renditions from an isolated renderer.
// Callers authorize access to each original independently of the cache.
package preview

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

const (
	// Thumbnail is the maximum long edge in pixels for a list image.
	Thumbnail = 320
	// Detail is the maximum long edge in pixels for a single file.
	Detail = 2048
	// MaxOriginal is the archive upload limit in bytes.
	MaxOriginal = 128 << 20
	// MaxJPEG bounds the renderer response in bytes.
	MaxJPEG = 8 << 20

	maxEntries = 512
	maxBytes   = 32 << 20
)

// ErrUnavailable indicates a busy or failed renderer. Callers can still
// offer the original and retry later.
var ErrUnavailable = errors.New("preview unavailable")

// Image pairs a JPEG with the scope of the evidence it represents.
// FirstPage is true for page one of a PDF, regardless of the upload metadata.
// Callers must treat both the image and its bytes as immutable.
type Image struct {
	JPEG      []byte
	FirstPage bool
}

// IsPDF recognizes the PDF signature used to select first-page rendering.
func IsPDF(head []byte) bool {
	return bytes.HasPrefix(head, []byte("%PDF-"))
}

type key struct {
	digest string
	size   int
}

// Client serializes cache misses before fetching originals, limiting the
// number of large files in memory. It is safe for concurrent use.
type Client struct {
	origin    string
	transport *http.Transport
	slot      chan struct{}
	mu        sync.Mutex
	images    map[key]*Image
	order     []key
	used      int
}

// New accepts a private renderer origin with an explicit port and no
// credentials or path. An empty origin disables rendering and returns nil.
func New(origin string) (*Client, error) {
	if origin == "" {
		return nil, nil
	}
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || origin != u.Scheme+"://"+u.Host {
		return nil, errors.New("SHADETREE_PREVIEW_URL requires an HTTP or HTTPS origin with a port")
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 {
		return nil, errors.New("invalid SHADETREE_PREVIEW_URL port")
	}
	return &Client{
		origin:    origin,
		transport: &http.Transport{DisableCompression: true, IdleConnTimeout: 30 * time.Second, MaxResponseHeaderBytes: 16 << 10},
		slot:      make(chan struct{}, 1),
		images:    make(map[key]*Image),
	}, nil
}

// Get returns a shared [Image] for the given original SHA-256 digest
// and size ([Thumbnail] or [Detail]). A nil result without error means no
// preview is available. load must read the authorized original and respect
// ctx. Its errors are returned unchanged. Failures are never cached.
func (c *Client) Get(ctx context.Context, digest string, size int, load func(context.Context) ([]byte, error)) (*Image, error) {
	if size != Thumbnail && size != Detail || digest == "" {
		return nil, ErrUnavailable
	}
	k := key{digest, size}
	select {
	case c.slot <- struct{}{}:
		defer func() { <-c.slot }()
	case <-ctx.Done():
		return nil, ErrUnavailable
	}
	// A previous request may have rendered these bytes while we waited.
	if data := c.Cached(digest, size); data != nil {
		return data, nil
	}
	original, err := load(ctx)
	if err != nil {
		return nil, err
	}
	if !Supported(original) || len(original) > MaxOriginal {
		return nil, nil
	}
	data, err := c.render(ctx, original, size)
	if err != nil || data == nil {
		return nil, err
	}
	img := &Image{JPEG: data, FirstPage: IsPDF(original)}
	c.remember(k, img)
	return img, nil
}

// Cached returns a shared [Image] or nil on a cache miss. Call it
// after checking access to this particular original to bypass the render queue.
func (c *Client) Cached(digest string, size int) *Image {
	k := key{digest, size}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.images[k]
}

// FIFO eviction bounds both the retained buffers and the index. A new
// application process starts with an empty cache.
func (c *Client) remember(k key, data *Image) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.order) >= maxEntries || c.used+cap(data.JPEG) > maxBytes {
		oldest := c.order[0]
		c.order = c.order[1:]
		c.used -= cap(c.images[oldest].JPEG)
		delete(c.images, oldest)
	}
	c.order = append(c.order, k)
	c.images[k] = data
	c.used += cap(data.JPEG)
}

func (c *Client) render(ctx context.Context, original []byte, size int) (data []byte, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+"/render/"+strconv.Itoa(size), bytes.NewReader(original))
	if err != nil {
		return nil, ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	// No environment proxies, redirects, cookies, archive headers or file names.
	resp, err := c.transport.RoundTrip(req)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer func() {
		if resp.Body.Close() != nil {
			data, err = nil, ErrUnavailable
		}
	}()
	if resp.StatusCode == http.StatusUnprocessableEntity {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" || resp.ContentLength > MaxJPEG {
		return nil, ErrUnavailable
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, MaxJPEG+1))
	if err != nil || len(data) > MaxJPEG || !bytes.HasSuffix(data, []byte{0xff, 0xd9}) {
		return nil, ErrUnavailable
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > size || cfg.Height > size {
		return nil, ErrUnavailable
	}
	return data, nil
}

// Supported recognizes candidate files from their first 512 bytes. The
// renderer must still decode them. Never trust a submitted name or MIME type.
func Supported(data []byte) bool {
	switch http.DetectContentType(data) {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "application/pdf":
		return true
	}
	if len(data) < 12 {
		return false
	}
	switch string(data[:4]) {
	case "II*\x00", "MM\x00*":
		return true
	}
	if string(data[4:8]) != "ftyp" {
		return false
	}
	switch string(data[8:12]) {
	case "heic", "heix", "hevc", "hevx", "mif1", "msf1", "avif", "avis":
		return true
	}
	return false
}
