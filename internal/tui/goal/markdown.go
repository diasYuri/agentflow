package goal

import (
	"fmt"
	"sync"

	"github.com/charmbracelet/glamour"
)

// markdownRenderer renders markdown for the assistant's
// conversation pane. It caches one TermRenderer per (style,
// width) pair so repeated renders at the same width are cheap.
//
// The renderer is goroutine-safe: the cache is protected by a
// mutex and glamour's TermRenderer itself is safe for
// concurrent use.
type markdownRenderer struct {
	mu    sync.Mutex
	cache map[rendererKey]*glamour.TermRenderer
	width int
}

type rendererKey struct {
	style string
	width int
}

// newMarkdownRenderer returns a renderer initialized for the
// given terminal width. A non-positive width means "do not
// word-wrap" (glamour's default behaviour for width 0).
func newMarkdownRenderer(width int) *markdownRenderer {
	return &markdownRenderer{
		cache: make(map[rendererKey]*glamour.TermRenderer),
		width: width,
	}
}

// SetWidth updates the wrap width used for new renderers.
// Existing cache entries are dropped; the next Render call
// rebuilds them on demand.
func (r *markdownRenderer) SetWidth(width int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.width == width {
		return
	}
	r.width = width
	r.cache = make(map[rendererKey]*glamour.TermRenderer)
}

// Render returns the markdown text rendered through the
// "auto" style at the configured width. Empty input is
// returned as an empty string with no error so callers can
// short-circuit. A glamour error is converted to the plain
// text plus a warning so the conversation pane never goes
// blank on a renderer failure.
func (r *markdownRenderer) Render(text string) (string, error) {
	if text == "" {
		return "", nil
	}
	r.mu.Lock()
	width := r.width
	r.mu.Unlock()

	tr, err := r.get("auto", width)
	if err != nil {
		return text, fmt.Errorf("markdown: build renderer: %w", err)
	}
	out, err := tr.Render(text)
	if err != nil {
		return text, fmt.Errorf("markdown: render: %w", err)
	}
	return out, nil
}

func (r *markdownRenderer) get(style string, width int) (*glamour.TermRenderer, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := rendererKey{style: style, width: width}
	if tr, ok := r.cache[key]; ok {
		return tr, nil
	}
	opts := []glamour.TermRendererOption{glamour.WithStandardStyle(style)}
	if width > 0 {
		opts = append(opts, glamour.WithWordWrap(width))
	}
	tr, err := glamour.NewTermRenderer(opts...)
	if err != nil {
		return nil, err
	}
	r.cache[key] = tr
	return tr, nil
}
