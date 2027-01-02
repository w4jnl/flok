package feed

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // decoded to its first frame when it is too large to go as it is
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Image is a picture the agent sent to the user. Only its name travels; the path stays on the
// agent's machine, where the picture is asked for by its item (Source.Item) and read when
// somebody looks at it.
type Image struct {
	Name string `json:"name"`
	Path string `json:"-"`
	size int64  // as sent: the file may be another picture by now
	at   time.Time
}

// maxImages is how many pictures of one message the feed shows.
const maxImages = 10

// imageTypes are the files a phone can show.
var imageTypes = []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".heic"}

// sentImages reads the result of a tool that sent files to the user (SendUserFile): what was
// delivered, so a path the tool refused is not among them.
func sentImages(raw json.RawMessage, at time.Time) (caption string, images []Image) {
	if !bytes.Contains(raw, []byte(`"attachments"`)) {
		return "", nil
	}
	var r struct {
		Caption     string `json:"caption"`
		Attachments []struct {
			Path    string `json:"path"`
			Size    int64  `json:"size"`
			IsImage bool   `json:"isImage"`
		} `json:"attachments"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return "", nil
	}
	for _, a := range r.Attachments {
		if a.IsImage && filepath.IsAbs(a.Path) && slices.Contains(imageTypes, strings.ToLower(filepath.Ext(a.Path))) && len(images) < maxImages {
			images = append(images, Image{Name: filepath.Base(a.Path), Path: a.Path, size: a.Size, at: at})
		}
	}
	return strings.TrimSpace(r.Caption), images
}

// Picture is an image as it travels.
type Picture struct {
	Mime string `json:"mime"`
	Data []byte `json:"data"`
}

// Bounds: of the file read, of what is decoded (memory), and of what is sent, small for the
// feed and large for the full screen. Pixels and not a longest side, so a long page stays
// readable.
const (
	maxImageFile   = 40 << 20
	maxImagePixels = 40_000_000
	largePixels    = 4_000_000
	largeBytes     = 3 << 20
	smallPixels    = 300_000
	smallBytes     = 150 << 10
)

// ErrImageGone: the file is not there any more, or is not the one that was sent.
var ErrImageGone = errors.New("the picture is gone: its file was removed or changed after it was sent")

// Read is the picture, made smaller when it is larger than a phone needs.
func (i Image) Read(small bool) (Picture, error) {
	st, err := os.Stat(i.Path)
	switch {
	case err != nil || !st.Mode().IsRegular() || i.size > 0 && st.Size() != i.size,
		!i.at.IsZero() && st.ModTime().After(i.at.Add(2*time.Second)): // the result is written just after the file is read
		return Picture{}, ErrImageGone
	case st.Size() > maxImageFile:
		return Picture{}, errors.New("the picture is too large to show")
	}
	f, err := os.Open(i.Path)
	if err != nil {
		return Picture{}, errors.New("the picture cannot be read")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxImageFile+1))
	if err != nil || len(data) > maxImageFile {
		return Picture{}, errors.New("the picture cannot be read")
	}
	return shrink(data, small)
}

func shrink(data []byte, small bool) (Picture, error) {
	pixels, most := largePixels, largeBytes
	if small {
		pixels, most = smallPixels, smallBytes
	}
	mime := http.DetectContentType(data)
	if len(data) > 12 && string(data[4:8]) == "ftyp" && slices.Contains([]string{"heic", "heix", "mif1"}, string(data[8:12])) {
		mime = "image/heic"
	}
	if !strings.HasPrefix(mime, "image/") {
		return Picture{}, errors.New("that file is not a picture")
	}
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil { // webp, heic: Go cannot decode them, a phone can
		if len(data) > largeBytes {
			return Picture{}, fmt.Errorf("the picture is too large to show (%s)", strings.TrimPrefix(mime, "image/"))
		}
		return Picture{mime, data}, nil
	}
	if c.Width <= 0 || c.Height <= 0 || c.Width > maxImagePixels/c.Height {
		return Picture{}, errors.New("the picture is too large to show")
	}
	if c.Width*c.Height <= pixels && len(data) <= most {
		return Picture{mime, data}, nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Picture{}, errors.New("the picture cannot be read")
	}
	dst := scaled(src, pixels)
	var out bytes.Buffer
	for _, q := range []int{85, 60, 35} {
		out.Reset()
		if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: q}); err != nil {
			return Picture{}, err
		}
		if out.Len() <= most {
			break
		}
	}
	return Picture{"image/jpeg", withExif(out.Bytes(), exif(data))}, nil
}

// scaled is src on white with at most so many pixels, each the average of those it stands for.
func scaled(src image.Image, pixels int) *image.RGBA {
	b := src.Bounds()
	full := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(full, full.Rect, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(full, full.Rect, src, b.Min, draw.Over)
	f := math.Sqrt(float64(pixels) / float64(b.Dx()*b.Dy()))
	if f >= 1 {
		return full
	}
	w, h := max(1, int(float64(b.Dx())*f)), max(1, int(float64(b.Dy())*f))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := y*b.Dy()/h, max((y+1)*b.Dy()/h, y*b.Dy()/h+1)
		for x := range w {
			x0, x1 := x*b.Dx()/w, max((x+1)*b.Dx()/w, x*b.Dx()/w+1)
			var sum [3]int
			for sy := y0; sy < y1; sy++ {
				row := full.Pix[sy*full.Stride+x0*4 : sy*full.Stride+x1*4]
				for i := 0; i < len(row); i += 4 {
					sum[0] += int(row[i])
					sum[1] += int(row[i+1])
					sum[2] += int(row[i+2])
				}
			}
			n := (y1 - y0) * (x1 - x0)
			p := dst.Pix[y*dst.Stride+x*4:]
			p[0], p[1], p[2], p[3] = uint8(sum[0]/n), uint8(sum[1]/n), uint8(sum[2]/n), 255
		}
	}
	return dst
}

// exif is the segment of a JPEG that says which way up a photo is, which Go's decoder does not
// apply and its encoder does not write; nil without one.
func exif(data []byte) []byte {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil
	}
	for i := 2; i+4 <= len(data) && data[i] == 0xFF && data[i+1] != 0xDA; {
		n := 2 + int(data[i+2])<<8 + int(data[i+3])
		if n < 4 || i+n > len(data) {
			return nil
		}
		if data[i+1] == 0xE1 && bytes.HasPrefix(data[i+4:i+n], []byte("Exif\x00")) {
			return data[i : i+n]
		}
		i += n
	}
	return nil
}

func withExif(jpg, segment []byte) []byte {
	if len(segment) == 0 {
		return jpg
	}
	return slices.Concat(jpg[:2], segment, jpg[2:])
}
