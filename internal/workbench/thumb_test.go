package workbench

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// noise is an image that does not compress, so its file is large.
func noise(w, h int, alpha bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	rnd := rand.New(rand.NewSource(1))
	rnd.Read(img.Pix)
	for i := 3; i < len(img.Pix); i += 4 {
		if !alpha {
			img.Pix[i] = 0xFF
		} else if img.Pix[i] == 0xFF {
			img.Pix[i] = 0x80
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withOrientation adds an EXIF APP1 segment with the given orientation.
func withOrientation(data []byte, o uint16) []byte {
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01")
	entry := make([]byte, 12)
	binary.BigEndian.PutUint16(entry[0:], 0x0112)
	binary.BigEndian.PutUint16(entry[2:], 3)
	binary.BigEndian.PutUint32(entry[4:], 1)
	binary.BigEndian.PutUint16(entry[8:], o)
	seg := append(append([]byte("Exif\x00\x00"), tiff...), append(entry, 0, 0, 0, 0)...)
	app1 := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(seg)+2))
	out := append([]byte{}, data[:2]...)
	out = append(append(out, app1...), seg...)
	return append(out, data[2:]...)
}

func TestThumbnails(t *testing.T) {
	s, session, root, _ := mediaServer(t)
	cookie := request(t, s, s.Host, "POST", "/api/login", `{"code":"pair"}`, nil).Result().Cookies()[0]
	getWith := func(path string, header map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://"+s.Host+"/api/thumb?session="+url.QueryEscape(session.ID)+"&path="+url.QueryEscape(path), nil)
		r.RemoteAddr = "127.0.0.1:1234"
		r.Host = s.Host
		r.AddCookie(cookie)
		for k, v := range header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	get := func(path, etag string) *httptest.ResponseRecorder {
		if etag == "" {
			return getWith(path, nil)
		}
		return getWith(path, map[string]string{"If-None-Match": etag})
	}
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	size := func(t *testing.T, w *httptest.ResponseRecorder) image.Point {
		t.Helper()
		cfg, _, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		return image.Pt(cfg.Width, cfg.Height)
	}

	big := encodePNG(t, noise(1200, 900, false))
	write("big.png", big)
	t.Run("large opaque image becomes a small JPEG", func(t *testing.T) {
		w := get("big.png", "")
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" {
			t.Fatalf("%d %q", w.Code, w.Header().Get("Content-Type"))
		}
		if got := size(t, w); got != image.Pt(512, 384) {
			t.Fatalf("size %v", got)
		}
		if w.Body.Len()*4 > len(big) {
			t.Fatalf("thumbnail %d bytes of %d", w.Body.Len(), len(big))
		}
		if w.Header().Get("Content-Security-Policy") == "" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("headers %v", w.Header())
		}
		tag := w.Header().Get("ETag")
		again := get("big.png", tag)
		if again.Code != http.StatusNotModified || again.Header().Get("Content-Type") != "" {
			t.Fatalf("unchanged: %d %q", again.Code, again.Header().Get("Content-Type"))
		}
		// A range of the same ETag is a range of the same bytes.
		part := getWith("big.png", map[string]string{"Range": "bytes=10-19", "If-Range": tag})
		if part.Code != http.StatusPartialContent || !bytes.Equal(part.Body.Bytes(), w.Body.Bytes()[10:20]) {
			t.Fatalf("range: %d %q", part.Code, part.Body.Bytes())
		}
	})
	t.Run("tall image fits its height", func(t *testing.T) {
		write("tall.png", encodePNG(t, noise(300, 1024, false)))
		if got := size(t, get("tall.png", "")); got != image.Pt(150, 512) {
			t.Fatalf("size %v", got)
		}
	})
	t.Run("transparency stays a PNG", func(t *testing.T) {
		write("alpha.png", encodePNG(t, noise(1000, 600, true)))
		w := get("alpha.png", "")
		if w.Header().Get("Content-Type") != "image/png" || size(t, w) != image.Pt(512, 307) {
			t.Fatalf("%q %v", w.Header().Get("Content-Type"), size(t, w))
		}
	})
	t.Run("small enough images are sent as they are", func(t *testing.T) {
		small := encodePNG(t, noise(500, 300, false))
		write("small.png", small)
		if w := get("small.png", ""); !bytes.Equal(w.Body.Bytes(), small) {
			t.Fatalf("changed: %d bytes", w.Body.Len())
		}
	})
	t.Run("huge images are not decoded", func(t *testing.T) {
		// A header claiming 10000×10000 pixels, then filler.
		huge := encodePNG(t, image.NewGray(image.Rect(0, 0, 1, 1)))
		binary.BigEndian.PutUint32(huge[16:], 10000)
		binary.BigEndian.PutUint32(huge[20:], 10000)
		huge = append(huge, make([]byte, 200<<10)...)
		write("huge.png", huge)
		if w := get("huge.png", ""); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), huge) {
			t.Fatalf("%d, %d bytes", w.Code, w.Body.Len())
		}
	})
	t.Run("rotated photos are sent as they are", func(t *testing.T) {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, noise(1200, 900, false), &jpeg.Options{Quality: 100}); err != nil {
			t.Fatal(err)
		}
		rotated := withOrientation(b.Bytes(), 6)
		write("rotated.jpg", rotated)
		if w := get("rotated.jpg", ""); !bytes.Equal(w.Body.Bytes(), rotated) {
			t.Fatalf("changed: %d bytes", w.Body.Len())
		}
		upright := withOrientation(b.Bytes(), 1)
		write("upright.jpg", upright)
		if got := size(t, get("upright.jpg", "")); got != image.Pt(512, 384) {
			t.Fatalf("upright size %v", got)
		}
	})
	t.Run("animated PNGs are sent as they are", func(t *testing.T) {
		still := encodePNG(t, noise(1000, 600, false))
		// An acTL chunk right after IHDR (8 + 25 bytes); its CRC is not checked.
		actl := append([]byte{0, 0, 0, 8}, append([]byte("acTL"), make([]byte, 12)...)...)
		apng := append(append(append([]byte{}, still[:33]...), actl...), still[33:]...)
		write("anim.png", apng)
		if w := get("anim.png", ""); !bytes.Equal(w.Body.Bytes(), apng) {
			t.Fatalf("changed: %d bytes", w.Body.Len())
		}
	})
	t.Run("animated formats are sent as they are", func(t *testing.T) {
		gif := append([]byte("GIF89a"), make([]byte, 200<<10)...)
		write("anim.gif", gif)
		if w := get("anim.gif", ""); w.Code != 200 || w.Body.Len() != len(gif) {
			t.Fatalf("%d, %d bytes", w.Code, w.Body.Len())
		}
	})
	t.Run("refusals match the media endpoint", func(t *testing.T) {
		if w := get("gone.png", ""); w.Code != http.StatusNotFound {
			t.Fatalf("missing: %d", w.Code)
		}
		write("notes.txt", []byte("hello"))
		if w := get("notes.txt", ""); w.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("text: %d", w.Code)
		}
		write("fake.png", []byte("not an image at all"))
		if w := get("fake.png", ""); w.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("fake: %d", w.Code)
		}
	})
	t.Run("rewritten files are fetched again", func(t *testing.T) {
		checkRevalidation(t, filepath.Join(root, "out.png"), func(etag string) *httptest.ResponseRecorder {
			return get("out.png", etag)
		})
	})
}

func TestThumbMemoryBudgetWaitsAndGivesUp(t *testing.T) {
	b := newBudget(10)
	if !b.acquire(nil, 8) {
		t.Fatal("first")
	}
	done := make(chan struct{})
	got := make(chan bool)
	go func() { got <- b.acquire(done, 5) }()
	b.release(8)
	if !<-got {
		t.Fatal("not woken by release")
	}
	close(done)
	if b.acquire(done, 6) {
		t.Fatal("over budget while cancelled")
	}
}
