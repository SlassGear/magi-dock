package workbench

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Thumbnails are made in memory for each request and never stored: the
// browser keeps them by ETag, so an unchanged file costs a 304.
const (
	thumbSide = 512 // long side, twice the conversation's thumbnails
	// Smaller files are sent as they are: scaling saves little.
	thumbMinBytes = 128 << 10
	// What decoding takes per source pixel at most: a progressive CMYK JPEG
	// keeps 16 bytes of coefficients besides its 4 of pixels.
	thumbPixelBytes = 20
)

// thumbMemory bounds the memory all decoding takes at once; an image that
// would need more than all of it (about 28 megapixels) is sent as it is.
var thumbMemory = newBudget(640 << 20)

// budget hands out bytes of memory, waiting until enough are free.
type budget struct {
	mu          sync.Mutex
	total, free int64
	wake        chan struct{}
}

func newBudget(n int64) *budget { return &budget{total: n, free: n, wake: make(chan struct{})} }

func (b *budget) acquire(done <-chan struct{}, n int64) bool {
	for {
		b.mu.Lock()
		if b.free >= n {
			b.free -= n
			b.mu.Unlock()
			return true
		}
		wake := b.wake
		b.mu.Unlock()
		select {
		case <-wake:
		case <-done:
			return false
		}
	}
}

func (b *budget) release(n int64) {
	b.mu.Lock()
	b.free += n
	close(b.wake)
	b.wake = make(chan struct{})
	b.mu.Unlock()
}

// thumb answers /api/thumb: the image scaled to fit thumbSide, or the file
// itself when scaling would not help or cannot be done safely (videos,
// animated or undecodable formats, small or huge images, rotated photos).
func (s *Server) thumb(w http.ResponseWriter, r *http.Request) {
	f, info, mime, ok := s.openMedia(w, r)
	if !ok {
		return
	}
	defer f.Close()
	mediaHeaders(w, mime)
	revalidate(w, info)
	// The answer differs from /api/media's for the same file version.
	etag := strings.TrimSuffix(fileETag(info), `"`) + `-t` + `"`
	w.Header().Set("ETag", etag)
	if etagMatch(r.Header.Get("If-None-Match"), etag) {
		// The kept answer's type may be the thumbnail's, not the file's.
		w.Header().Del("Content-Type")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	// Whether a file is scaled depends only on its content, so one ETag
	// always names the same bytes, Range requests included.
	if info.Size() >= thumbMinBytes {
		if data, kind, ok := scaled(r, f, mime); ok {
			w.Header().Set("Content-Type", kind)
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
			return
		}
		if r.Context().Err() != nil {
			return
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
	}
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// scaled reads the image and encodes it at thumbnail size: JPEG when it is
// opaque, PNG when it is not.
func scaled(r *http.Request, f *os.File, mime string) ([]byte, string, bool) {
	switch mime {
	case "image/png", "image/jpeg", "image/webp", "image/bmp":
	default:
		// GIF keeps its animation; AVIF is not decoded here.
		return nil, "", false
	}
	cfg, _, err := image.DecodeConfig(bufio.NewReader(f))
	if err != nil || max(cfg.Width, cfg.Height) <= thumbSide {
		return nil, "", false
	}
	sw, sh := int64(cfg.Width), int64(cfg.Height)
	tw, th := int64(thumbSide), sh*thumbSide/sw
	if sh > sw {
		tw, th = sw*thumbSide/sh, thumbSide
	}
	tw, th = max(1, tw), max(1, th)
	// The decoded image, the scaler's 32 bytes per column of each source
	// row, and the thumbnail.
	need := sw*sh*thumbPixelBytes + tw*sh*32 + tw*th*4
	if need > thumbMemory.total {
		return nil, "", false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, "", false
	}
	if mime == "image/jpeg" && rotated(f) {
		// Browsers turn the original by its EXIF orientation; a scaled copy
		// would lose it.
		return nil, "", false
	}
	if mime == "image/png" && animated(f) {
		// An APNG keeps its animation.
		return nil, "", false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, "", false
	}
	if !thumbMemory.acquire(r.Context().Done(), need) {
		return nil, "", false
	}
	defer thumbMemory.release(need)
	src, _, err := image.Decode(bufio.NewReader(f))
	if err != nil {
		return nil, "", false
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, int(tw), int(th)))
	// BiLinear widens with the reduction, so every source pixel counts.
	draw.BiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	src = nil
	var out bytes.Buffer
	if dst.Opaque() {
		err = jpeg.Encode(&out, dst, &jpeg.Options{Quality: 82})
		return out.Bytes(), "image/jpeg", err == nil
	}
	err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, dst)
	return out.Bytes(), "image/png", err == nil
}

// rotated reports a JPEG whose EXIF orientation is not upright.
func rotated(r io.Reader) bool {
	br := bufio.NewReader(r)
	var mark [2]byte
	if _, err := io.ReadFull(br, mark[:]); err != nil || mark != [2]byte{0xFF, 0xD8} {
		return false
	}
	for {
		if _, err := io.ReadFull(br, mark[:]); err != nil || mark[0] != 0xFF {
			return false
		}
		// 0xFF may pad before a marker.
		for mark[1] == 0xFF {
			c, err := br.ReadByte()
			if err != nil {
				return false
			}
			mark[1] = c
		}
		// Start of scan or end of image: no EXIF before the pixels.
		if mark[1] == 0xDA || mark[1] == 0xD9 {
			return false
		}
		var size [2]byte
		if _, err := io.ReadFull(br, size[:]); err != nil {
			return false
		}
		n := int(binary.BigEndian.Uint16(size[:])) - 2
		if n < 0 {
			return false
		}
		if mark[1] != 0xE1 {
			if _, err := br.Discard(n); err != nil {
				return false
			}
			continue
		}
		seg := make([]byte, n)
		if _, err := io.ReadFull(br, seg); err != nil {
			return false
		}
		if o := exifOrientation(seg); o > 1 {
			return true
		}
	}
}

// exifOrientation reads the orientation tag of an APP1 segment, 0 if none.
func exifOrientation(seg []byte) int {
	if len(seg) < 14 || string(seg[:6]) != "Exif\x00\x00" {
		return 0
	}
	t := seg[6:]
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	ifd := int(bo.Uint32(t[4:8]))
	if ifd < 8 || ifd+2 > len(t) {
		return 0
	}
	count := int(bo.Uint16(t[ifd:]))
	for i := 0; i < count; i++ {
		e := ifd + 2 + 12*i
		if e+12 > len(t) {
			return 0
		}
		if bo.Uint16(t[e:]) == 0x0112 {
			return int(bo.Uint16(t[e+8:]))
		}
	}
	return 0
}

// etagMatch reports an If-None-Match that names etag (weakly compared).
func etagMatch(header, etag string) bool {
	for _, v := range strings.Split(header, ",") {
		v = strings.TrimPrefix(strings.TrimSpace(v), "W/")
		if v == "*" || v == etag {
			return true
		}
	}
	return false
}

// animated reports a PNG with an animation control chunk (an APNG).
func animated(r io.Reader) bool {
	br := bufio.NewReader(r)
	if _, err := br.Discard(8); err != nil {
		return false
	}
	var head [8]byte
	for {
		if _, err := io.ReadFull(br, head[:]); err != nil {
			return false
		}
		switch string(head[4:]) {
		case "acTL":
			return true
		case "IDAT", "IEND":
			// acTL comes before the image data.
			return false
		}
		// The chunk's data and its CRC.
		if _, err := br.Discard(int(binary.BigEndian.Uint32(head[:4])) + 4); err != nil {
			return false
		}
	}
}
