package httpd

import (
	"bytes"
	"context"

	"github.com/a-h/templ"
)

// renderHTML renders a templ component to an HTML string (SSE fragments).
func renderHTML(c templ.Component) string {
	var buf bytes.Buffer
	if err := c.Render(context.Background(), &buf); err != nil {
		return ""
	}
	return buf.String()
}
