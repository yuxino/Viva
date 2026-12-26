package library

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io/fs"
	"net/url"
	"path"
	"strings"

	_ "golang.org/x/image/webp"
)

var ErrImage = errors.New("invalid or unsupported local image")

const (
	maxImageBytes = 24 << 20
	maxDimension  = 16_384
	maxPixels     = 32_000_000
)

func (l *Library) ReadImage(docPath, source string) ([]byte, error) {
	if !documentPath(docPath) {
		return nil, ErrInvalidPath
	}
	u, err := url.Parse(source)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.RawQuery != "" || u.Path == "" || path.IsAbs(u.Path) || strings.ContainsAny(u.Path, "\\:\x00") {
		return nil, ErrInvalidPath
	}
	name := path.Join(path.Dir(docPath), u.Path)
	if !validPath(name) {
		return nil, ErrInvalidPath
	}
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
	default:
		return nil, ErrImage
	}
	dir, err := l.directory(path.Dir(name))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	raw, _, err := readFile(dir, path.Base(name), maxImageBytes)
	if err != nil {
		return nil, err
	}
	data := []byte(raw)
	if err = validateImage(data, ext); err != nil {
		return nil, err
	}
	return data, nil
}

// PasteImage returns a portable Markdown destination relative to the document,
// never an absolute path or an application-specific resource identifier.
func (l *Library) PasteImage(docPath string, pngBytes []byte) (string, error) {
	if !documentPath(docPath) {
		return "", ErrInvalidPath
	}
	if err := validateImage(pngBytes, ".png"); err != nil {
		return "", err
	}
	if _, err := png.Decode(bytes.NewReader(pngBytes)); err != nil {
		return "", ErrImage
	}
	parent, err := l.directory(path.Dir(docPath))
	if err != nil {
		return "", err
	}
	defer parent.Close()
	assets, err := openChild(parent, "assets", true)
	if err != nil {
		return "", err
	}
	defer assets.Close()
	digest := sha256.Sum256(pngBytes)
	name := fmt.Sprintf("viva-%x.png", digest[:16])
	rel := path.Join("assets", name)
	raw := string(pngBytes)
	err = writeAtomic(assets, name, raw, 0600, true, func() error {
		return l.checkParent(assets, path.Join(path.Dir(docPath), rel))
	})
	if errors.Is(err, fs.ErrExist) {
		stored, _, readErr := readFile(assets, name, maxImageBytes)
		if readErr != nil || stored != raw {
			return "", ErrConflict
		}
		return rel, nil
	}
	if err != nil {
		return "", err
	}
	return rel, nil
}

func validateImage(data []byte, ext string) error {
	if len(data) > maxImageBytes {
		return ErrTooLarge
	}
	if ext == ".jpg" {
		ext = ".jpeg"
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || "."+format != ext || !dimensionsOK(cfg.Width, cfg.Height) {
		return ErrImage
	}
	switch ext {
	case ".png":
		if !stillChunks(data[8:], true) {
			return ErrImage
		}
	case ".webp":
		if len(data) < 12 || int(binary.LittleEndian.Uint32(data[4:])) != len(data)-8 || !stillChunks(data[12:], false) {
			return ErrImage
		}
	case ".gif":
		if !boundedGIF(data) {
			return ErrImage
		}
	}
	return nil
}

func dimensionsOK(width, height int) bool {
	return width > 0 && height > 0 && width <= maxDimension && height <= maxDimension && width*height <= maxPixels
}

// Parse chunk boundaries, so byte sequences inside compressed pixels are not
// mistaken for animation control chunks.
func stillChunks(data []byte, isPNG bool) bool {
	pixels := false
	for len(data) >= 8 {
		var n int
		if isPNG {
			n = int(binary.BigEndian.Uint32(data)) + 12
			if n > len(data) || n < 12 {
				return false
			}
			switch string(data[4:8]) {
			case "acTL", "fcTL", "fdAT":
				return false
			case "IDAT":
				pixels = true
			case "IEND":
				return pixels && n == 12 && len(data) == 12
			}
		} else {
			n = int(binary.LittleEndian.Uint32(data[4:])) + 8
			if n > len(data) || n < 8 {
				return false
			}
			switch string(data[:4]) {
			case "ANIM", "ANMF":
				return false
			case "VP8X":
				if n < 9 || data[8]&2 != 0 {
					return false
				}
			case "VP8 ", "VP8L":
				pixels = true
			}
			n += n % 2
			if n > len(data) {
				return false
			}
		}
		data = data[n:]
	}
	return !isPNG && pixels && len(data) == 0
}

func boundedGIF(data []byte) bool {
	if len(data) < 13 {
		return false
	}
	colorTable := func(packed byte) int {
		if packed&0x80 == 0 {
			return 0
		}
		return 3 << (1 + int(packed&7))
	}
	frames, total := 0, 0
	for pos := 13 + colorTable(data[10]); pos < len(data); {
		switch data[pos] {
		case 0x3b:
			return frames > 0 && pos == len(data)-1
		case 0x21:
			pos += 2
		case 0x2c:
			if len(data)-pos < 10 {
				return false
			}
			w, h := int(binary.LittleEndian.Uint16(data[pos+5:])), int(binary.LittleEndian.Uint16(data[pos+7:]))
			if !dimensionsOK(w, h) {
				return false
			}
			frames++
			total += w * h
			if frames > 256 || total > 128_000_000 {
				return false
			}
			pos += 11 + colorTable(data[pos+9])
		default:
			return false
		}
		for {
			if pos >= len(data) {
				return false
			}
			n := int(data[pos])
			pos += n + 1
			if n == 0 {
				break
			}
		}
	}
	return false
}
