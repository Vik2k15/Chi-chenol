package grouper

import (
	"image"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

type Box struct {
	X      int
	Y      int
	Width  int
	Height int
}

type Detection struct {
	Text       string
	Confidence float64
	Box        Box
}

type RGB struct {
	R, G, B uint8
}

type MaskRegion struct {
	WinX0   int
	WinY0   int
	GW      int
	GH      int
	Step    int
	Visited []uint8
}

type Bubble struct {
	OriginalText   string
	TranslatedText string
	Confidence     float64
	Lines          []Detection
	UnionBox       Box
	RenderBox      Box
	BgColor        RGB
	IsUniformBg    bool
	IsDarkBg       bool
	Expanded       bool
	Mask           *MaskRegion
}

var (
	onlyDigitsRe = regexp.MustCompile(`^\d{1,3}$`)
	watermarkRe  = regexp.MustCompile(`(?i)(https?://|www\.|\.com|\.cn|\.net|bilibili|kuaikan|colamanga)`)
	punctOnlyRe  = regexp.MustCompile(`^[!?？！…\.]+$`)
)

func hasCJK(s string) bool {
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) || // Han (Chino/Kanji)
			(r >= 0x3400 && r <= 0x4DBF) || // Han Ext A
			(r >= 0x3040 && r <= 0x30FF) || // Hiragana + Katakana (Japonés)
			(r >= 0x31F0 && r <= 0x31FF) || // Katakana Ext
			(r >= 0xAC00 && r <= 0xD7AF) || // Hangul Syllables (Coreano)
			(r >= 0x1100 && r <= 0x11FF) || // Hangul Jamo
			(r >= 0x3130 && r <= 0x318F) { // Hangul Compat Jamo
			return true
		}
	}
	return false
}

func hasAlphaNum(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func HasUsefulText(text string, conf, minConf float64) bool {
	clean := strings.TrimSpace(text)
	if clean == "" || conf < minConf {
		return false
	}
	if hasCJK(clean) {
		return true
	}
	// Dejar intactos signos de exclamación estilizados del dibujante (ej: "!!!", "?!") sin caracteres CJK
	if punctOnlyRe.MatchString(clean) {
		return false
	}
	if hasAlphaNum(clean) && conf >= math.Max(0.75, minConf) {
		if onlyDigitsRe.MatchString(clean) || watermarkRe.MatchString(clean) {
			return false
		}
		return true
	}
	return false
}

func pixelRGB(img *image.RGBA, x, y int) RGB {
	b := img.Bounds()
	if x < b.Min.X {
		x = b.Min.X
	} else if x >= b.Max.X {
		x = b.Max.X - 1
	}
	if y < b.Min.Y {
		y = b.Min.Y
	} else if y >= b.Max.Y {
		y = b.Max.Y - 1
	}
	i := img.PixOffset(x, y)
	return RGB{R: img.Pix[i], G: img.Pix[i+1], B: img.Pix[i+2]}
}

func colorDist(a, b RGB) float64 {
	dr := float64(a.R) - float64(b.R)
	dg := float64(a.G) - float64(b.G)
	db := float64(a.B) - float64(b.B)
	return math.Sqrt(dr*dr + dg*dg + db*db)
}

func luminance(c RGB) float64 {
	return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
}

func medianUint8(vals []uint8) uint8 {
	if len(vals) == 0 {
		return 255
	}
	cp := make([]int, len(vals))
	for i, v := range vals {
		cp[i] = int(v)
	}
	sort.Ints(cp)
	m := len(cp) / 2
	if len(cp)%2 == 1 {
		return uint8(cp[m])
	}
	return uint8((cp[m-1] + cp[m]) / 2)
}

type bgAnalysis struct {
	BgColor   RGB
	IsUniform bool
	IsDarkBg  bool
}

func analyzeBackground(img *image.RGBA, box Box) bgAnalysis {
	b := img.Bounds()
	pad := 4
	x0 := max(b.Min.X, box.X-pad)
	y0 := max(b.Min.Y, box.Y-pad)
	x1 := min(b.Max.X-1, box.X+box.Width+pad)
	y1 := min(b.Max.Y-1, box.Y+box.Height+pad)

	stepX := max(2, (x1-x0)/14)
	stepY := max(2, (y1-y0)/14)

	var samples []RGB
	for x := x0; x <= x1; x += stepX {
		samples = append(samples, pixelRGB(img, x, y0), pixelRGB(img, x, y1))
	}
	for y := y0; y <= y1; y += stepY {
		samples = append(samples, pixelRGB(img, x0, y), pixelRGB(img, x1, y))
	}
	if len(samples) == 0 {
		return bgAnalysis{BgColor: RGB{255, 255, 255}}
	}

	rs := make([]uint8, len(samples))
	gs := make([]uint8, len(samples))
	bs := make([]uint8, len(samples))
	for i, s := range samples {
		rs[i], gs[i], bs[i] = s.R, s.G, s.B
	}
	bg := RGB{R: medianUint8(rs), G: medianUint8(gs), B: medianUint8(bs)}

	closeCnt := 0
	var totalDist float64
	for _, s := range samples {
		d := colorDist(s, bg)
		totalDist += d
		if d <= 32 {
			closeCnt++
		}
	}
	matchRatio := float64(closeCnt) / float64(len(samples))
	avgDist := totalDist / float64(len(samples))

	return bgAnalysis{
		BgColor:   bg,
		IsUniform: matchRatio >= 0.62 && avgDist <= 42,
		IsDarkBg:  luminance(bg) < 128,
	}
}

func hasBarrierBetween(img *image.RGBA, a, b Box, refBg RGB) bool {
	ax, ay := float64(a.X)+float64(a.Width)/2, float64(a.Y)+float64(a.Height)/2
	bx, by := float64(b.X)+float64(b.Width)/2, float64(b.Y)+float64(b.Height)/2
	dist := math.Hypot(bx-ax, by-ay)
	if dist < 4 {
		return false
	}

	steps := int(math.Min(40, math.Max(8, math.Ceil(dist/2))))
	brightBg := luminance(refBg) >= 140
	consec, maxConsec := 0, 0

	for i := 1; i < steps; i++ {
		t := float64(i) / float64(steps)
		sx := int(math.Round(ax + (bx-ax)*t))
		sy := int(math.Round(ay + (by-ay)*t))
		inA := sx >= a.X && sx <= a.X+a.Width && sy >= a.Y && sy <= a.Y+a.Height
		inB := sx >= b.X && sx <= b.X+b.Width && sy >= b.Y && sy <= b.Y+b.Height
		if inA || inB {
			consec = 0
			continue
		}
		px := pixelRGB(img, sx, sy)
		d := colorDist(px, refBg)
		isDarkLine := brightBg && luminance(px) < 115 && d > 55
		if isDarkLine || d > 75 {
			consec++
			if consec > maxConsec {
				maxConsec = consec
			}
		} else {
			consec = 0
		}
	}
	return maxConsec >= 2
}

func isVertical(d Detection) bool {
	return float64(d.Box.Height) > float64(d.Box.Width)*1.45 && len([]rune(strings.TrimSpace(d.Text))) >= 2
}

func hOverlapRatio(a, b Box) float64 {
	ov := min(a.X+a.Width, b.X+b.Width) - max(a.X, b.X)
	if ov <= 0 {
		return 0
	}
	return float64(ov) / float64(max(1, min(a.Width, b.Width)))
}

func vOverlapRatio(a, b Box) float64 {
	ov := min(a.Y+a.Height, b.Y+b.Height) - max(a.Y, b.Y)
	if ov <= 0 {
		return 0
	}
	return float64(ov) / float64(max(1, min(a.Height, b.Height)))
}

type annotatedDet struct {
	Detection
	bg bgAnalysis
}

func shouldMerge(img *image.RGBA, a, b annotatedDet) bool {
	vA, vB := isVertical(a.Detection), isVertical(b.Detection)
	dx := max(0, max(a.Box.X-(b.Box.X+b.Box.Width), b.Box.X-(a.Box.X+a.Box.Width)))
	dy := max(0, max(a.Box.Y-(b.Box.Y+b.Box.Height), b.Box.Y-(a.Box.Y+a.Box.Height)))

	csA := a.Box.Height
	if vA {
		csA = a.Box.Width
	}
	csB := b.Box.Height
	if vB {
		csB = b.Box.Width
	}
	charSize := math.Max(12, math.Min(54, float64(csA+csB)/2.0))

	geoClose := false
	if vA && vB {
		vOv := vOverlapRatio(a.Box, b.Box)
		if float64(dx) <= charSize*1.35 && float64(dy) <= charSize*0.9 && (vOv >= 0.25 || float64(dy) <= charSize*0.6) {
			geoClose = true
		}
	} else if !vA && !vB {
		hOv := hOverlapRatio(a.Box, b.Box)
		sameRow := vOverlapRatio(a.Box, b.Box) >= 0.45 && float64(dx) <= charSize*1.1
		stacked := float64(dy) <= charSize*0.85 && (hOv >= 0.25 || float64(dx) <= charSize*0.55)
		if sameRow || stacked {
			geoClose = true
		}
	} else {
		if float64(dx) <= charSize*0.85 && float64(dy) <= charSize*0.85 {
			geoClose = true
		}
	}
	if !geoClose {
		return false
	}

	if a.bg.IsUniform && b.bg.IsUniform && colorDist(a.bg.BgColor, b.bg.BgColor) > 65 {
		return false
	}
	refBg := b.bg.BgColor
	if a.bg.IsUniform {
		refBg = a.bg.BgColor
	}
	return !hasBarrierBetween(img, a.Box, b.Box, refBg)
}

func detectBubbleInterior(img *image.RGBA, unionBox Box, bg bgAnalysis) (Box, *MaskRegion, bool) {
	if !bg.IsUniform {
		return unionBox, nil, false
	}
	bounds := img.Bounds()
	maxExpX := min(130, max(55, int(math.Round(float64(unionBox.Width)*0.9))))
	maxExpY := min(90, max(45, int(math.Round(float64(unionBox.Height)*0.85))))

	winX0 := max(bounds.Min.X, unionBox.X-maxExpX)
	winY0 := max(bounds.Min.Y, unionBox.Y-maxExpY)
	winX1 := min(bounds.Max.X-1, unionBox.X+unionBox.Width+maxExpX)
	winY1 := min(bounds.Max.Y-1, unionBox.Y+unionBox.Height+maxExpY)

	w := winX1 - winX0 + 1
	h := winY1 - winY0 + 1
	if w <= 4 || h <= 4 || w*h > 240000 {
		return unionBox, nil, false
	}

	step := 2
	gw := (w + step - 1) / step
	gh := (h + step - 1) / step
	visited := make([]uint8, gw*gh)
	queue := make([]int, 0, gw*gh/2)

	isBgGrid := func(gx, gy int) bool {
		px := winX0 + gx*step
		py := winY0 + gy*step
		if px >= bounds.Max.X || py >= bounds.Max.Y {
			return false
		}
		return colorDist(pixelRGB(img, px, py), bg.BgColor) <= 22
	}

	sx0 := max(0, (unionBox.X-3-winX0)/step)
	sy0 := max(0, (unionBox.Y-3-winY0)/step)
	sx1 := min(gw-1, (unionBox.X+unionBox.Width+3-winX0)/step)
	sy1 := min(gh-1, (unionBox.Y+unionBox.Height+3-winY0)/step)

	for gy := sy0; gy <= sy1; gy++ {
		for gx := sx0; gx <= sx1; gx++ {
			idx := gy*gw + gx
			if visited[idx] == 0 && isBgGrid(gx, gy) {
				visited[idx] = 1
				queue = append(queue, idx)
			}
		}
	}
	if len(queue) == 0 {
		return unionBox, nil, false
	}

	minGX, minGY, maxGX, maxGY := gw, gh, 0, 0
	touchedBoundary := 0
	filled := 0
	dirs := [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}}

	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		gx := cur % gw
		gy := cur / gw
		filled++
		if gx < minGX {
			minGX = gx
		}
		if gx > maxGX {
			maxGX = gx
		}
		if gy < minGY {
			minGY = gy
		}
		if gy > maxGY {
			maxGY = gy
		}
		if gx == 0 || gx == gw-1 || gy == 0 || gy == gh-1 {
			touchedBoundary++
		}
		for _, d := range dirs {
			nx, ny := gx+d[0], gy+d[1]
			if nx < 0 || nx >= gw || ny < 0 || ny >= gh {
				continue
			}
			nIdx := ny*gw + nx
			if visited[nIdx] == 0 && isBgGrid(nx, ny) {
				visited[nIdx] = 1
				queue = append(queue, nIdx)
			}
		}
	}

	boundaryRatio := float64(touchedBoundary) / float64(2*(gw+gh))
	if boundaryRatio > 0.35 || float64(filled)/float64(gw*gh) > 0.82 {
		return unionBox, nil, false
	}

	rawX0 := winX0 + minGX*step
	rawY0 := winY0 + minGY*step
	rawX1 := winX0 + maxGX*step
	rawY1 := winY0 + maxGY*step

	midGY0 := minGY + int(float64(maxGY-minGY)*0.28)
	midGY1 := minGY + int(math.Ceil(float64(maxGY-minGY)*0.72))
	safeLeft, safeRight := rawX0, rawX1

	for gy := midGY0; gy <= midGY1; gy++ {
		rowL, rowR := -1, -1
		for gx := minGX; gx <= maxGX; gx++ {
			if visited[gy*gw+gx] == 1 {
				if rowL == -1 {
					rowL = gx
				}
				rowR = gx
			}
		}
		if rowL != -1 && rowR != -1 {
			lx := winX0 + rowL*step
			rx := winX0 + rowR*step
			if lx > safeLeft {
				safeLeft = lx
			}
			if rx < safeRight {
				safeRight = rx
			}
		}
	}

	inset := 10
	innerX := max(rawX0+inset, min(safeLeft+inset, unionBox.X))
	innerRight := min(rawX1-inset, max(safeRight-inset, unionBox.X+unionBox.Width))
	innerY := max(rawY0+inset, unionBox.Y-14)
	innerBottom := min(rawY1-inset, unionBox.Y+unionBox.Height+14)

	innerW := max(unionBox.Width, innerRight-innerX)
	innerH := max(unionBox.Height, innerBottom-innerY)
	// Evitar que el texto se desborde a colas de globo o pelo/nubes claras adyacentes
	clampedW := min(innerW, int(math.Round(float64(unionBox.Width)*1.38)))
	clampedH := min(innerH, int(math.Round(float64(unionBox.Height)*1.24)))

	// Mantener el centro anclado cerca del centro del texto original (para respetar la curva del globo)
	origCX := float64(unionBox.X) + float64(unionBox.Width)/2.0
	origCY := float64(unionBox.Y) + float64(unionBox.Height)/2.0
	cx := origCX*0.7 + (float64(innerX+innerRight)/2.0)*0.3
	cy := origCY*0.8 + (float64(innerY+innerBottom)/2.0)*0.2

	interior := Box{
		X:      max(rawX0+inset, int(math.Round(cx-float64(clampedW)/2.0))),
		Y:      max(rawY0+inset, int(math.Round(cy-float64(clampedH)/2.0))),
		Width:  clampedW,
		Height: clampedH,
	}
	mask := &MaskRegion{
		WinX0:   winX0,
		WinY0:   winY0,
		GW:      gw,
		GH:      gh,
		Step:    step,
		Visited: visited,
	}
	return interior, mask, true
}

func GroupDetections(detections []Detection, img *image.RGBA, minConf float64, sourceLang string) []Bubble {
	var valid []annotatedDet
	for _, d := range detections {
		if d.Box.Width < 6 || d.Box.Height < 6 {
			continue
		}
		if !HasUsefulText(d.Text, d.Confidence, minConf) {
			continue
		}
		d.Text = strings.TrimSpace(d.Text)
		valid = append(valid, annotatedDet{
			Detection: d,
			bg:        analyzeBackground(img, d.Box),
		})
	}
	if len(valid) == 0 {
		return nil
	}

	parent := make([]int, len(valid))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		if parent[i] != i {
			parent[i] = find(parent[i])
		}
		return parent[i]
	}
	unite := func(i, j int) {
		ri, rj := find(i), find(j)
		if ri != rj {
			parent[ri] = rj
		}
	}

	for i := 0; i < len(valid); i++ {
		for j := i + 1; j < len(valid); j++ {
			if shouldMerge(img, valid[i], valid[j]) {
				unite(i, j)
			}
		}
	}

	groups := map[int][]annotatedDet{}
	for i := range valid {
		r := find(i)
		groups[r] = append(groups[r], valid[i])
	}

	var bubbles []Bubble
	for _, items := range groups {
		vCnt := 0
		for _, it := range items {
			if isVertical(it.Detection) {
				vCnt++
			}
		}
		isVertGroup := vCnt > len(items)/2

		sort.Slice(items, func(i, j int) bool {
			a, b := items[i].Box, items[j].Box
			if isVertGroup {
				colDiff := (b.X + b.Width/2) - (a.X + a.Width/2)
				if math.Abs(float64(colDiff)) > float64(min(a.Width, b.Width))*0.6 {
					return colDiff < 0
				}
				return a.Y < b.Y
			}
			rowDiff := (a.Y + a.Height/2) - (b.Y + b.Height/2)
			if math.Abs(float64(rowDiff)) > float64(min(a.Height, b.Height))*0.55 {
				return rowDiff < 0
			}
			return a.X < b.X
		})

		// Coreano usa espacios entre palabras; chino y japonés unen líneas sin espacio
		sep := " "
		if sourceLang != "ko" && hasCJK(items[0].Text) {
			sep = ""
		}
		texts := make([]string, len(items))
		lines := make([]Detection, len(items))
		minX, minY := items[0].Box.X, items[0].Box.Y
		maxX, maxY := items[0].Box.X+items[0].Box.Width, items[0].Box.Y+items[0].Box.Height
		confSum := 0.0

		for idx, it := range items {
			texts[idx] = it.Text
			lines[idx] = it.Detection
			confSum += it.Confidence
			if it.Box.X < minX {
				minX = it.Box.X
			}
			if it.Box.Y < minY {
				minY = it.Box.Y
			}
			if it.Box.X+it.Box.Width > maxX {
				maxX = it.Box.X + it.Box.Width
			}
			if it.Box.Y+it.Box.Height > maxY {
				maxY = it.Box.Y + it.Box.Height
			}
		}

		unionBox := Box{
			X:      max(0, minX),
			Y:      max(0, minY),
			Width:  max(1, maxX-minX),
			Height: max(1, maxY-minY),
		}
		bgInfo := analyzeBackground(img, unionBox)
		renderBox, mask, expanded := detectBubbleInterior(img, unionBox, bgInfo)

		bubbles = append(bubbles, Bubble{
			OriginalText: strings.TrimSpace(strings.Join(texts, sep)),
			Confidence:   confSum / float64(len(items)),
			Lines:        lines,
			UnionBox:     unionBox,
			RenderBox:    renderBox,
			BgColor:      bgInfo.BgColor,
			IsUniformBg:  bgInfo.IsUniform,
			IsDarkBg:     bgInfo.IsDarkBg,
			Expanded:     expanded,
			Mask:         mask,
		})
	}

	// Orden de lectura según idioma:
	// - Japonés (Manga): arriba hacia abajo, y en la misma franja de DERECHA a IZQUIERDA
	// - Chino (Manhua) y Coreano (Manhwa/Webtoon): arriba hacia abajo, de izquierda a derecha
	sort.Slice(bubbles, func(i, j int) bool {
		dy := bubbles[i].UnionBox.Y - bubbles[j].UnionBox.Y
		if math.Abs(float64(dy)) > 65 {
			return dy < 0
		}
		if sourceLang == "ja" {
			return bubbles[i].UnionBox.X > bubbles[j].UnionBox.X
		}
		return bubbles[i].UnionBox.X < bubbles[j].UnionBox.X
	})

	return bubbles
}
