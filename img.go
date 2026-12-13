package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Convierte el color con transparencia a un color RGB normal.
func opaqueRGB(c color.RGBA) (uint8, uint8, uint8) {
	if c.A == 0 {
		return 0, 0, 0
	}
	r := uint16(c.R) * 255 / uint16(c.A)
	g := uint16(c.G) * 255 / uint16(c.A)
	b := uint16(c.B) * 255 / uint16(c.A)
	return uint8(min(r, 255)), uint8(min(g, 255)), uint8(min(b, 255))
}

func renderImage(data []byte, maxCols, maxRows int) (string, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", err
	}

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()

	if w <= 0 || h <= 0 {
		return "", fmt.Errorf("imagen vacía")
	}

	if maxCols <= 0 || maxRows <= 0 {
		return "", fmt.Errorf("dimensiones de renderizado inválidas")
	}

	scale := float64(maxCols) / float64(w)

	if s := float64(maxRows*2) / float64(h); s < scale {
		scale = s
	}

	tw := max(1, int(float64(w)*scale))
	th := max(2, int(float64(h)*scale))

	if th%2 != 0 {
		th--
	}

	if th < 2 {
		th = 2
	}

	dst := image.NewRGBA(image.Rect(0, 0, tw, th))

	xdraw.CatmullRom.Scale(
		dst,
		dst.Bounds(),
		img,
		b,
		xdraw.Over,
		nil,
	)

	var sb strings.Builder

	for y := 0; y < th; y += 2 {
		for x := 0; x < tw; x++ {
			t := dst.RGBAAt(x, y)
			u := dst.RGBAAt(x, y+1)

			switch {
			case t.A < 8 && u.A < 8:
				sb.WriteString("\x1b[49m ")

			case u.A < 8:
				r, g, b := opaqueRGB(t)
				fmt.Fprintf(
					&sb,
					"\x1b[49;38;2;%d;%d;%dm▀\x1b[39m",
					r, g, b,
				)

			case t.A < 8:
				r, g, b := opaqueRGB(u)
				fmt.Fprintf(
					&sb,
					"\x1b[49;38;2;%d;%d;%dm▄\x1b[39m",
					r, g, b,
				)

			default:
				r1, g1, b1 := opaqueRGB(t)
				r2, g2, b2 := opaqueRGB(u)

				fmt.Fprintf(
					&sb,
					"\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm▀",
					r1, g1, b1,
					r2, g2, b2,
				)
			}
		}

		sb.WriteString("\x1b[0m")

		if y+2 < th {
			sb.WriteString("\n")
		}
	}

	return sb.String(), nil
}

func renderAvatar(data []byte, cols, rows int) (string, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", err
	}

	b := img.Bounds()

	side := min(b.Dx(), b.Dy())
	if side <= 0 {
		return "", fmt.Errorf("imagen vacía")
	}

	if cols <= 0 || rows <= 0 {
		return "", fmt.Errorf("dimensiones de avatar inválidas")
	}

	x0 := b.Min.X + (b.Dx()-side)/2
	y0 := b.Min.Y + (b.Dy()-side)/2

	src := image.Rect(
		x0,
		y0,
		x0+side,
		y0+side,
	)

	tw := cols
	th := rows * 2

	dst := image.NewRGBA(image.Rect(0, 0, tw, th))

	xdraw.CatmullRom.Scale(
		dst,
		dst.Bounds(),
		img,
		src,
		xdraw.Over,
		nil,
	)

	var sb strings.Builder

	for y := 0; y < th; y += 2 {
		for x := 0; x < tw; x++ {
			t := dst.RGBAAt(x, y)
			u := dst.RGBAAt(x, y+1)

			switch {
			case t.A < 8 && u.A < 8:
				sb.WriteString("\x1b[49m ")

			case u.A < 8:
				r, g, b := opaqueRGB(t)
				fmt.Fprintf(
					&sb,
					"\x1b[49;38;2;%d;%d;%dm▀\x1b[39m",
					r, g, b,
				)

			case t.A < 8:
				r, g, b := opaqueRGB(u)
				fmt.Fprintf(
					&sb,
					"\x1b[49;38;2;%d;%d;%dm▄\x1b[39m",
					r, g, b,
				)

			default:
				r1, g1, b1 := opaqueRGB(t)
				r2, g2, b2 := opaqueRGB(u)

				fmt.Fprintf(
					&sb,
					"\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm▀",
					r1, g1, b1,
					r2, g2, b2,
				)
			}
		}

		sb.WriteString("\x1b[0m")

		if y+2 < th {
			sb.WriteString("\n")
		}
	}

	return sb.String(), nil
}
