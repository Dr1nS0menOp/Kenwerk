// SPDX-License-Identifier: Apache-2.0

package linkpreview

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
)

const (
	// The limits of a picture before a pixel of it is read, so a small file cannot ask for much
	// memory. A picture made for a card is about 1200 by 630.
	maxPictureSide   = 4096
	maxPicturePixels = 6_000_000
	// maxStoredPicture bounds the PNG that is kept; the table holds the same limit.
	maxStoredPicture = 512 << 10
)

// storedSides are the sizes tried for the longest side, until the PNG fits maxStoredPicture.
var storedSides = []int{640, 480, 320}

// errPicture is a picture that is not shown, whatever is wrong with it.
var errPicture = errors.New("the picture is not a PNG, JPEG or GIF of a size that is shown")

// format is a kind of picture a preview takes, known by its first bytes only: what the other site
// calls it counts for nothing.
type format struct {
	start  string
	size   func(io.Reader) (image.Config, error)
	decode func(io.Reader) (image.Image, error)
}

var formats = []format{
	{"\x89PNG\r\n\x1a\n", png.DecodeConfig, png.Decode},
	{"\xff\xd8\xff", jpeg.DecodeConfig, jpeg.Decode},
	{"GIF87a", gif.DecodeConfig, gif.Decode},
	{"GIF89a", gif.DecodeConfig, gif.Decode},
}

// redraw decodes a picture and draws it again as a PNG of at most 640 pixels a side, so nothing of
// the file but its pixels reaches a reader. Of a GIF that moves it keeps the first frame.
func redraw(ctx context.Context, file []byte) ([]byte, error) {
	f, ok := formatOf(file)
	if !ok {
		return nil, errPicture
	}
	size, err := f.size(bytes.NewReader(file))
	if err != nil || !isShownSize(size) {
		return nil, errPicture
	}
	picture, err := f.decode(untilDone{ctx, bytes.NewReader(file)})
	if err != nil {
		return nil, errPicture
	}
	for _, side := range storedSides {
		var out bytes.Buffer
		if err := png.Encode(&out, scaled(picture, side)); err != nil {
			return nil, err
		}
		if out.Len() <= maxStoredPicture {
			return out.Bytes(), nil
		}
	}
	return nil, errPicture
}

func formatOf(file []byte) (format, bool) {
	for _, f := range formats {
		if bytes.HasPrefix(file, []byte(f.start)) {
			return f, true
		}
	}
	return format{}, false
}

func isShownSize(size image.Config) bool {
	return size.Width > 0 && size.Height > 0 && size.Width <= maxPictureSide && size.Height <= maxPictureSide &&
		size.Width*size.Height <= maxPicturePixels
}

// untilDone stops a decoder when the time of the preview is over: a file of a few hundred kilobytes
// can hold thousands of passes over the same pixels.
type untilDone struct {
	ctx  context.Context
	next io.Reader
}

func (u untilDone) Read(p []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	return u.next.Read(p)
}

// scaled draws a picture with its longest side at most side pixels. Each new pixel is the average
// of the pixels it stands for, which keeps small text and lines readable.
func scaled(picture image.Image, side int) *image.NRGBA {
	from := picture.Bounds()
	width, height := from.Dx(), from.Dy()
	if longest := max(width, height); longest > side {
		width, height = max(width*side/longest, 1), max(height*side/longest, 1)
	}
	out := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		top := from.Min.Y + y*from.Dy()/height
		bottom := max(from.Min.Y+(y+1)*from.Dy()/height, top+1)
		for x := range width {
			left := from.Min.X + x*from.Dx()/width
			right := max(from.Min.X+(x+1)*from.Dx()/width, left+1)
			out.SetNRGBA(x, y, averageOf(picture, image.Rect(left, top, right, bottom)))
		}
	}
	return out
}

func averageOf(picture image.Image, area image.Rectangle) color.NRGBA {
	var r, g, b, a, n uint64
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			pr, pg, pb, pa := picture.At(x, y).RGBA()
			r, g, b, a, n = r+uint64(pr), g+uint64(pg), b+uint64(pb), a+uint64(pa), n+1
		}
	}
	if a == 0 {
		return color.NRGBA{}
	}
	// RGBA gives premultiplied 16-bit values, and NRGBA wants plain 8-bit ones.
	return color.NRGBA{R: uint8(r * 255 / a), G: uint8(g * 255 / a), B: uint8(b * 255 / a), A: uint8(a / n >> 8)} // #nosec G115 -- premultiplied, so r, g and b never pass a and each quotient is at most 255; a/n is a 16-bit average, so a/n>>8 is too.
}
