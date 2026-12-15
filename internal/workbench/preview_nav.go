package workbench

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
)

// The preview panel's Back and Forward (docs/architecture.md#previews). A
// framed page is on another origin, so the panel can neither read where it
// is nor drive its history; the browser's own history is shared with the
// workbench's routes. So HTML a preview serves to a frame ends with this
// script, which tells the panel each address the frame shows (load: the
// document's own first report, as it is read); the panel
// keeps the list and moves the frame with location.replace, which adds no
// history entry.
const previewNavScript = `<script>/* agent-workbench: tells the preview panel where this frame is */` +
	`(function(){if(window.parent===window)return;` +
	`function s(r,d){try{parent.postMessage({type:"aw-preview-nav",url:location.href,replace:!!r,load:!!d},"*")}catch(e){}}` +
	`s(0,1);addEventListener("hashchange",function(){s()});addEventListener("popstate",function(){s()});` +
	`["pushState","replaceState"].forEach(function(n){var f=history[n];if(typeof f!=="function")return;` +
	`history[n]=function(){var v=f.apply(this,arguments);s(n==="replaceState");return v}})})();</script>`

// previewNavMax: larger pages are served as they are; the panel then only
// knows that the frame loaded.
const previewNavMax = 8 << 20

// framed: a request for a frame's page, or from a browser that does not say
// what it is for (the script does nothing outside a frame).
func framed(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "", "iframe", "frame":
		return true
	}
	return false
}

// htmlFile: whether a file is served as HTML: by its extension, or sniffed
// when it has none. XHTML is left alone, as a script after its root element
// would not parse.
func htmlFile(name string, head []byte) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".htm":
		return true
	case "":
		return strings.HasPrefix(http.DetectContentType(head), "text/html")
	}
	return false
}

// withNav appends the script after the document, so it never comes before
// a doctype.
func withNav(page []byte) []byte {
	out := make([]byte, 0, len(page)+len(previewNavScript))
	return append(append(out, page...), previewNavScript...)
}

// navETag keeps a page with the script apart from the same page without it
// in the browser's cache.
func navETag(w http.ResponseWriter) {
	if tag := w.Header().Get("ETag"); tag != "" {
		w.Header().Set("ETag", strings.TrimSuffix(tag, `"`)+`-nav"`)
	}
	w.Header().Add("Vary", "Sec-Fetch-Dest")
}

// addNavToResponse appends the script to an uncompressed HTML page a
// service preview answers a frame with; anything else passes unchanged.
func addNavToResponse(resp *http.Response) error {
	if resp.Request == nil || resp.Request.Method == http.MethodHead || !framed(resp.Request) || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified {
		return nil
	}
	if enc := resp.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		return nil
	}
	if t, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || t != "text/html" {
		return nil
	}
	if resp.ContentLength > previewNavMax {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, previewNavMax+1))
	if err != nil {
		return err
	}
	if len(data) > previewNavMax {
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(data), resp.Body), resp.Body}
		return nil
	}
	resp.Body.Close()
	data = withNav(data)
	resp.Body = io.NopCloser(bytes.NewReader(data))
	resp.ContentLength = int64(len(data))
	resp.Header.Set("Content-Length", strconv.Itoa(len(data)))
	if tag := resp.Header.Get("ETag"); tag != "" {
		resp.Header.Set("ETag", strings.TrimSuffix(tag, `"`)+`-nav"`)
	}
	resp.Header.Add("Vary", "Sec-Fetch-Dest")
	return nil
}
