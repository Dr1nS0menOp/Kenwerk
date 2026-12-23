// SPDX-License-Identifier: Apache-2.0

package linkpreview

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

func plainPicture(width, height int) *image.NRGBA {
	p := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i := range p.Pix {
		p.Pix[i] = 0xff
	}
	return p
}

func asPNG(t *testing.T, p image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, p); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// claimedPNG is a small file whose head claims a size: what a decoder would make room for.
func claimedPNG(t *testing.T, width, height uint32) []byte {
	t.Helper()
	file := asPNG(t, plainPicture(1, 1))
	head := file[12:29] // the kind and the content of the first chunk
	binary.BigEndian.PutUint32(head[4:], width)
	binary.BigEndian.PutUint32(head[8:], height)
	binary.BigEndian.PutUint32(file[29:], crc32.ChecksumIEEE(head))
	return file
}

func TestAFileThatIsNoPictureOfAShownSizeIsRefused(t *testing.T) {
	good := asPNG(t, plainPicture(4, 4))
	for name, file := range map[string][]byte{
		"nothing":               nil,
		"markup":                []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"a web picture":         []byte("RIFF\x00\x00\x00\x00WEBPVP8 "),
		"a cut file":            good[:len(good)-30],
		"only the first bytes":  []byte("\x89PNG\r\n\x1a\n"),
		"markup after a start":  []byte("GIF89a<script>alert(1)</script>"),
		"a side too long":       asPNG(t, plainPicture(maxPictureSide+1, 1)),
		"too many pixels":       asPNG(t, plainPicture(3000, 2001)),
		"a size that overflows": claimedPNG(t, 0x7fffffff, 0x7fffffff),
	} {
		if out, err := redraw(context.Background(), file); err == nil {
			t.Errorf("%s gave a picture of %d bytes", name, len(out))
		}
	}
}

// A decoder reads through a reader that ends with the time of the preview, so a file made to take
// long cannot hold a node.
func TestDrawingAPictureEndsWithTheTimeOfThePreview(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := redraw(ctx, asPNG(t, plainPicture(4, 4))); err == nil {
		t.Fatal("a picture was drawn after the time was over")
	}
}

func TestAPictureIsDrawnAgainAsASmallPNGWithoutWhatItCarried(t *testing.T) {
	const words = "GPS 52.37 4.89"
	secret := []byte(words)
	large := plainPicture(1200, 630)
	large.Set(0, 0, color.NRGBA{R: 1, A: 255})
	var asJPEG, asGIF bytes.Buffer
	if err := jpeg.Encode(&asJPEG, large, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&asGIF, large, nil); err != nil {
		t.Fatal(err)
	}
	comment := append([]byte{0xff, 0xfe, 0, byte(len(words) + 2)}, secret...)
	withComment := append(append([]byte{0xff, 0xd8}, comment...), asJPEG.Bytes()[2:]...)
	for name, file := range map[string][]byte{"png": append(asPNG(t, large), secret...), "jpeg": withComment, "gif": asGIF.Bytes()} {
		out, err := redraw(context.Background(), file)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if bytes.Contains(out, secret) {
			t.Errorf("%s: the new picture carries what the file did", name)
		}
		size, kind, err := image.DecodeConfig(bytes.NewReader(out))
		if err != nil || kind != "png" || size.Width != 640 || size.Height != 336 {
			t.Errorf("%s became a %s of %d by %d (%v)", name, kind, size.Width, size.Height, err)
		}
	}
}

func TestAMovingPictureShowsItsFirstFrame(t *testing.T) {
	frame := func(c color.Color) *image.Paletted {
		p := image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{c, color.Black})
		return p
	}
	var file bytes.Buffer
	if err := gif.EncodeAll(&file, &gif.GIF{Image: []*image.Paletted{frame(color.White), frame(color.NRGBA{R: 255, A: 255})}, Delay: []int{1, 1}}); err != nil {
		t.Fatal(err)
	}
	out, err := redraw(context.Background(), file.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, _ := p.At(3, 3).RGBA(); r != 0xffff || g != 0xffff || b != 0xffff {
		t.Errorf("the pixel is %x %x %x, want white", r, g, b)
	}
}

// Noise does not compress, so the largest size tried would not fit the table.
func TestAPictureThatStaysLargeIsDrawnSmaller(t *testing.T) {
	noise := plainPicture(900, 900)
	if _, err := rand.Read(noise.Pix); err != nil {
		t.Fatal(err)
	}
	for i := 3; i < len(noise.Pix); i += 4 {
		noise.Pix[i] = 0xff
	}
	out, err := redraw(context.Background(), asPNG(t, noise))
	if err != nil || len(out) > maxStoredPicture {
		t.Fatalf("%d bytes, %v", len(out), err)
	}
}

func TestAThinPictureKeepsAtLeastOnePixel(t *testing.T) {
	out, err := redraw(context.Background(), asPNG(t, plainPicture(2000, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if size, _, err := image.DecodeConfig(bytes.NewReader(out)); err != nil || size.Height != 1 || size.Width != 640 {
		t.Errorf("%+v %v", size, err)
	}
}
