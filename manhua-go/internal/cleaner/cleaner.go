package cleaner

import (
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"manhua-translator/internal/config"
	"manhua-translator/internal/grouper"
)

type Renderer struct {
	otFont *opentype.Font
	faces  map[int]font.Face
}

func NewRenderer(ttfBytes []byte) (*Renderer, error) {
	f, err := opentype.Parse(ttfBytes)
	if err != nil {
		return nil, fmt.Errorf("error parseando fuente TTF: %w", err)
	}
	return &Renderer{
		otFont: f,
		faces:  make(map[int]font.Face),
	}, nil
}

func (r *Renderer) faceForSize(px int) (font.Face, error) {
	if fc, ok := r.faces[px]; ok {
		return fc, nil
	}
	fc, err := opentype.NewFace(r.otFont, &opentype.FaceOptions{
		Size:    float64(px),
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return nil, err
	}
	r.faces[px] = fc
	return fc, nil
}

func (r *Renderer) Close() {
	for _, fc := range r.faces {
		_ = fc.Close()
	}
	r.faces = nil
}

func blendPixel(img *image.RGBA, x, y int, rgb grouper.RGB, alpha float64) {
	b := img.Bounds()
	if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
		return
	}
	i := img.PixOffset(x, y)
	if alpha >= 0.999 {
		img.Pix[i] = rgb.R
		img.Pix[i+1] = rgb.G
		img.Pix[i+2] = rgb.B
		img.Pix[i+3] = 255
		return
	}
	inv := 1.0 - alpha
	img.Pix[i] = uint8(math.Round(float64(img.Pix[i])*inv + float64(rgb.R)*alpha))
	img.Pix[i+1] = uint8(math.Round(float64(img.Pix[i+1])*inv + float64(rgb.G)*alpha))
	img.Pix[i+2] = uint8(math.Round(float64(img.Pix[i+2])*inv + float64(rgb.B)*alpha))
	img.Pix[i+3] = 255
}

func cleanBubbles(src *image.RGBA, bubbles []grouper.Bubble) *image.RGBA {
	b := src.Bounds()
	out := image.NewRGBA(b)
	copy(out.Pix, src.Pix)
	w, h := b.Dx(), b.Dy()

	for _, bub := range bubbles {
		if strings.TrimSpace(bub.TranslatedText) == "" {
			continue
		}
		if bub.IsUniformBg && bub.Mask != nil {
			m := bub.Mask
			inMask := func(px, py int) bool {
				gx := (px - m.WinX0) / m.Step
				gy := (py - m.WinY0) / m.Step
				if gx < 0 || gx >= m.GW || gy < 0 || gy >= m.GH {
					return false
				}
				return m.Visited[gy*m.GW+gx] == 1
			}

			isEnclosedByMask := func(px, py int) bool {
				const maxR = 16
				hasL, hasR, hasU, hasD := false, false, false, false
				for d := 2; d <= maxR; d += 2 {
					if !hasL && inMask(px-d, py) {
						hasL = true
					}
					if !hasR && inMask(px+d, py) {
						hasR = true
					}
					if !hasU && inMask(px, py-d) {
						hasU = true
					}
					if !hasD && inMask(px, py+d) {
						hasD = true
					}
					if hasL && hasR && hasU && hasD {
						return true
					}
				}
				return false
			}

			pad := 5
			for _, ln := range bub.Lines {
				// Extender horizontalmente para atrapar puntos suspensivos/signos ("...", ".", "~")
				// que el OCR recorta justo afuera del borde de la línea dentro del mismo globo blanco
				extraX := min(44, max(24, ln.Box.Height))
				x0 := max(0, ln.Box.X-extraX)
				y0 := max(0, ln.Box.Y-pad)
				x1 := min(w-1, ln.Box.X+ln.Box.Width+extraX)
				y1 := min(h-1, ln.Box.Y+ln.Box.Height+pad)
				for y := y0; y <= y1; y++ {
					for x := x0; x <= x1; x++ {
						strict := x >= ln.Box.X-1 && x <= ln.Box.X+ln.Box.Width+1 &&
							y >= ln.Box.Y-1 && y <= ln.Box.Y+ln.Box.Height+1
						if strict || (x >= ln.Box.X-pad && x <= ln.Box.X+ln.Box.Width+pad && inMask(x, y)) || isEnclosedByMask(x, y) {
							blendPixel(out, x, y, bub.BgColor, 1.0)
						}
					}
				}
			}

			rx0 := max(0, bub.RenderBox.X)
			ry0 := max(0, bub.RenderBox.Y)
			rx1 := min(w-1, bub.RenderBox.X+bub.RenderBox.Width)
			ry1 := min(h-1, bub.RenderBox.Y+bub.RenderBox.Height)
			for y := ry0; y <= ry1; y++ {
				for x := rx0; x <= rx1; x++ {
					if inMask(x, y) || isEnclosedByMask(x, y) {
						blendPixel(out, x, y, bub.BgColor, 1.0)
					}
				}
			}
		} else if bub.IsUniformBg {
			// Limpiar solo cada línea OCR (en vez del rectángulo unión entero) para nunca tapar fondo entre globos
			pad := 4
			for _, ln := range bub.Lines {
				x0 := max(0, ln.Box.X-pad)
				y0 := max(0, ln.Box.Y-pad)
				x1 := min(w-1, ln.Box.X+ln.Box.Width+pad)
				y1 := min(h-1, ln.Box.Y+ln.Box.Height+pad)
				for y := y0; y <= y1; y++ {
					for x := x0; x <= x1; x++ {
						ed := min(min(x-x0, x1-x), min(y-y0, y1-y))
						alpha := 1.0
						if ed < 3 {
							alpha = float64(ed+1) / 4.0
						}
						blendPixel(out, x, y, bub.BgColor, alpha)
					}
				}
			}
		} else {
			// Fondo artístico complejo o globo escalonado:
			// Borrar al 100% el núcleo de cada línea OCR (cero "fantasma" chino detrás) y suavizar solo el borde exterior de 3px.
			pad := 5
			cornerR := 7.0
			for _, ln := range bub.Lines {
				x0 := max(0, ln.Box.X-pad)
				y0 := max(0, ln.Box.Y-pad)
				x1 := min(w-1, ln.Box.X+ln.Box.Width+pad)
				y1 := min(h-1, ln.Box.Y+ln.Box.Height+pad)
				for y := y0; y <= y1; y++ {
					for x := x0; x <= x1; x++ {
						dx := math.Max(0, math.Max(float64(x0)+cornerR-float64(x), float64(x)-(float64(x1)-cornerR)))
						dy := math.Max(0, math.Max(float64(y0)+cornerR-float64(y), float64(y)-(float64(y1)-cornerR)))
						cd := math.Hypot(dx, dy)
						if cd > cornerR {
							continue
						}
						ed := math.Min(math.Min(float64(x-x0), float64(x1-x)), math.Min(float64(y-y0), float64(y1-y)))
						ed = math.Min(ed, cornerR-cd)
						alpha := 1.0
						if ed < 3 {
							alpha = (ed + 0.5) / 3.5
						}
						blendPixel(out, x, y, bub.BgColor, alpha)
					}
				}
			}
		}
	}
	return out
}

func measurePx(fc font.Face, s string) float64 {
	return float64(font.MeasureString(fc, s)) / 64.0
}

func wrapLines(fc font.Face, text string, maxWidth float64, allowHyphen bool) ([]string, bool) {
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil, false
	}

	var lines []string
	cur := ""
	hyphenated := false
	for _, w := range words {
		if cur == "" {
			if measurePx(fc, w) > maxWidth {
				if !allowHyphen {
					// Rechazar este tamaño de fuente para intentar achicar antes de cortar una palabra con guión
					return nil, true
				}
				hyphenated = true
				var part []rune
				for _, ch := range w {
					cand := string(append(part, ch))
					if len(part) > 0 && measurePx(fc, cand+"-") > maxWidth {
						lines = append(lines, string(part)+"-")
						part = []rune{ch}
					} else {
						part = append(part, ch)
					}
				}
				cur = string(part)
			} else {
				cur = w
			}
		} else {
			cand := cur + " " + w
			if measurePx(fc, cand) <= maxWidth {
				cur = cand
			} else {
				lines = append(lines, cur)
				if measurePx(fc, w) > maxWidth && !allowHyphen {
					return nil, true
				}
				cur = w
			}
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}

	// Balancear visualmente si quedó en 2 líneas desparejas
	if len(lines) == 2 && len(words) >= 3 && !hyphenated {
		bestDiff := math.MaxFloat64
		var best []string
		for k := 1; k < len(words); k++ {
			l1 := strings.Join(words[:k], " ")
			l2 := strings.Join(words[k:], " ")
			w1, w2 := measurePx(fc, l1), measurePx(fc, l2)
			if w1 <= maxWidth && w2 <= maxWidth {
				diff := math.Abs(w1 - w2)
				if diff < bestDiff {
					bestDiff = diff
					best = []string{l1, l2}
				}
			}
		}
		if best != nil {
			return best, false
		}
	}
	return lines, hyphenated
}

type layoutResult struct {
	face       font.Face
	fontSize   int
	lineHeight float64
	lines      []string
	totalH     float64
}

func (r *Renderer) fitText(text string, boxW, boxH, origLineH int) (layoutResult, error) {
	usableW := math.Max(28, float64(boxW)*0.90)
	usableH := math.Max(18, float64(boxH)*0.88)

	// Mantener escala proporcional al tamaño de letra original del cómic
	capByOrig := 22
	if origLineH > 0 {
		capByOrig = min(24, max(12, int(math.Round(float64(origLineH)*0.76))))
	}
	maxFS := min(capByOrig, max(11, int(math.Round(math.Min(usableH*0.58, usableW*0.20)))))
	const minFS = 9

	// 1ª pasada: intentar encajar SIN cortar ninguna palabra con guión
	for fs := maxFS; fs >= minFS; fs-- {
		fc, err := r.faceForSize(fs)
		if err != nil {
			return layoutResult{}, err
		}
		lines, neededHyphen := wrapLines(fc, text, usableW, false)
		if neededHyphen || len(lines) == 0 {
			continue
		}
		lh := float64(fs) * 1.20
		totalH := float64(len(lines)) * lh
		maxW := 0.0
		for _, l := range lines {
			if w := measurePx(fc, l); w > maxW {
				maxW = w
			}
		}
		if totalH <= usableH && maxW <= usableW*1.02 {
			return layoutResult{face: fc, fontSize: fs, lineHeight: lh, lines: lines, totalH: totalH}, nil
		}
	}

	// 2ª pasada (solo si una palabra larguísima no entra ni a minFS): permitir guión
	fc, err := r.faceForSize(minFS)
	if err != nil {
		return layoutResult{}, err
	}
	lines, _ := wrapLines(fc, text, usableW*1.06, true)
	lh := float64(minFS) * 1.15
	return layoutResult{face: fc, fontSize: minFS, lineHeight: lh, lines: lines, totalH: float64(len(lines)) * lh}, nil
}

func drawOutlinedText(dst *image.RGBA, fc font.Face, text string, centerX, baselineY float64, fillCol, strokeCol color.RGBA, strokeRadius float64) {
	tw := measurePx(fc, text)
	startX := centerX - tw/2.0

	// Borde/trazo de contraste alrededor del texto (12 puntos en círculo para contorno suave)
	if strokeRadius > 0 {
		strokeDrawer := &font.Drawer{
			Dst:  dst,
			Src:  image.NewUniform(strokeCol),
			Face: fc,
		}
		const steps = 12
		for s := 0; s < steps; s++ {
			ang := (2 * math.Pi * float64(s)) / float64(steps)
			ox := startX + math.Cos(ang)*strokeRadius
			oy := baselineY + math.Sin(ang)*strokeRadius
			strokeDrawer.Dot = fixed.Point26_6{
				X: fixed.Int26_6(math.Round(ox * 64)),
				Y: fixed.Int26_6(math.Round(oy * 64)),
			}
			strokeDrawer.DrawString(text)
		}
	}

	// Texto principal nítido
	fillDrawer := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(fillCol),
		Face: fc,
		Dot: fixed.Point26_6{
			X: fixed.Int26_6(math.Round(startX * 64)),
			Y: fixed.Int26_6(math.Round(baselineY * 64)),
		},
	}
	fillDrawer.DrawString(text)
}

func (r *Renderer) RenderAndSave(src *image.RGBA, bubbles []grouper.Bubble, outPath string, cfg config.Config) error {
	dst := cleanBubbles(src, bubbles)
	w, h := dst.Bounds().Dx(), dst.Bounds().Dy()

	for _, bub := range bubbles {
		txt := strings.TrimSpace(bub.TranslatedText)
		if txt == "" {
			continue
		}
		if cfg.UppercaseText {
			txt = strings.ToUpper(txt)
		}

		target := bub.RenderBox
		if !bub.Expanded {
			target = grouper.Box{
				X:      max(2, bub.UnionBox.X-4),
				Y:      max(2, bub.UnionBox.Y-3),
				Width:  min(w-4, max(bub.UnionBox.Width+8, 64)),
				Height: min(h-4, max(bub.UnionBox.Height+6, 28)),
			}
		}
		if target.X+target.Width > w-2 {
			target.X = max(2, w-2-target.Width)
		}

		avgLineH := 0
		if len(bub.Lines) > 0 {
			for _, ln := range bub.Lines {
				avgLineH += ln.Box.Height
			}
			avgLineH /= len(bub.Lines)
		}

		lay, err := r.fitText(txt, target.Width, target.Height, avgLineH)
		if err != nil {
			continue
		}

		cx := float64(target.X) + float64(target.Width)/2.0
		cy := float64(target.Y) + float64(target.Height)/2.0
		startY := cy - lay.totalH/2.0 + float64(lay.fontSize)*0.86

		fillCol := color.RGBA{R: 18, G: 18, B: 18, A: 255}
		strokeCol := color.RGBA{R: 255, G: 255, B: 255, A: 255}
		if bub.IsDarkBg {
			fillCol = color.RGBA{R: 255, G: 255, B: 255, A: 255}
			strokeCol = color.RGBA{R: 0, G: 0, B: 0, A: 255}
		}
		strokeR := 1.4
		if !bub.IsUniformBg {
			strokeR = 2.4
		}

		for i, line := range lay.lines {
			ly := startY + float64(i)*lay.lineHeight
			drawOutlinedText(dst, lay.face, line, cx, ly, fillCol, strokeCol, strokeR)
		}
	}

	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()

	if strings.EqualFold(cfg.OutputFormat, "png") {
		return png.Encode(f, dst)
	}
	return jpeg.Encode(f, dst, &jpeg.Options{Quality: cfg.OutputQuality})
}
