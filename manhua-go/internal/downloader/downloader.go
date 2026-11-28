package downloader

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"

	"manhua-translator/internal/config"
)

const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type PageKind string

const (
	KindChapter PageKind = "chapter" // Página con imágenes de un capítulo / galería
	KindIndex   PageKind = "index"   // Índice / lista de capítulos o episodios
	KindMixed   PageKind = "mixed"   // Tiene tanto enlaces de capítulos como imágenes de contenido
	KindOther   PageKind = "other"   // Página común / sin suficientes imágenes ni capítulos
)

type ImageCandidate struct {
	URL        string
	Alt        string
	AnchorHref string
	DOMOrder   int
	Score      int
	InMain     bool
	PathGroup  string
	Width      int
	Height     int
	SizeBytes  int
}

type ChapterLink struct {
	Title    string
	URL      string
	Number   float64
	HasNum   bool
	DOMOrder int
	Score    int
	Pattern  string
}

type Inspection struct {
	URL               string
	FinalURL          string
	Title             string
	SuggestedFolder   string
	Kind              PageKind
	KindReason        string
	Images            []ImageCandidate
	RejectedImgCount  int
	ChapterThumbCount int
	Chapters          []ChapterLink
	BlockedReason     string
	UsedJS            bool
}

type DownloadOptions struct {
	StrictChapterMode bool   // filtra íconos, banners, avatares y miniaturas ajenas al capítulo
	ConvertFormat     string // "jpg" (alta calidad 95%), "png" (sin pérdida) o "keep" (formato original)
	JPEGQuality       int    // calidad JPEG cuando ConvertFormat == "jpg" (por defecto 95)
	MinWidth          int
	MinHeight         int
	MinBytes          int
	Delay             time.Duration
	OnProgress        func(done, total, kept, skipped int, msg string)
}

type DownloadResult struct {
	FolderName string
	DestDir    string
	Saved      int
	Converted  int
	Skipped    int
	Failed     int
	Files      []string
}

func DefaultDownloadOptions() DownloadOptions {
	return DownloadOptions{
		StrictChapterMode: true,
		ConvertFormat:     "jpg",
		JPEGQuality:       95,
		MinWidth:          300,
		MinHeight:         250,
		MinBytes:          12 * 1024,
		Delay:             120 * time.Millisecond,
	}
}

var (
	httpClient = &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			ForceAttemptHTTP2:   false,
			MaxIdleConns:        10,
			IdleConnTimeout:     60 * time.Second,
			TLSHandshakeTimeout: 15 * time.Second,
		},
	}

	junkImageKeywords = []string{
		"logo", "favicon", "avatar", "gravatar", "emoji", "smiley", "sticker",
		"icon", "sprite", "spinner", "loader", "loading", "banner", "advert",
		"/ads/", "/ad/", "adserver", "doubleclick", "googlesyndication",
		"sponsor", "patreon", "ko-fi", "kofi", "paypal", "liberapay", "tipeee",
		"facebook", "twitter", "discord", "instagram", "youtube", "reddit", "mastodon",
		"badge", "button", "btn_", "btn-", "arrow", "flag", "pixel", "tracker",
		"1x1", "blank.", "placeholder", "watermark", "share-", "social", "cc-by",
		"creativecommons", "rss", "feed",
	}

	chromeContainerRe = regexp.MustCompile(`(?i)\b(header|footer|nav|navbar|menu|sidebar|aside|widget|comment|comments|related|recommend|promo|sponsor|donate|support|share|social|cookie|popup|modal|ad-|ads-|banner|breadcrumb|pagination|pager)\b`)
	mainContainerRe   = regexp.MustCompile(`(?i)\b(main|article|reader|reading|chapter|comic|manga|manhua|manhwa|webtoon|episode|gallery|viewer|pages|comicpage|entry-content|post-content|chapter-content|chapter-list|episodes)\b`)

	// Patrones fuertes de capítulo/episodio en URL o texto
	chapterURLRe   = regexp.MustCompile(`(?i)(?:^|[/_.-])(ep|episode|episodio|cap|capitulo|chapter|ch|vol|volume|tomo|issue|part|parte|webcomic)[/_.-]?0*(\d+(?:[._-]\d+)?)`)
	chapterTextRe  = regexp.MustCompile(`(?i)(?:^|\b)(cap[íi]tulo|cap\.?|chapter|ch\.?|episodio|ep\.?|episode|tomo|vol\.?|volumen|parte|issue|#)\s*0*(\d+(?:[.,]\d+)?)`)
	trailingNumRe  = regexp.MustCompile(`/0*(\d{1,5})(?:\.[a-z0-9]{2,5})?/?$`)
	digitsRunRe    = regexp.MustCompile(`\d+`)
	paginationRe   = regexp.MustCompile(`(?i)(^|\b)(next|prev|previous|anterior|siguiente|first|last|primero|último|ultimo|older|newer)(\b|$)|[?&]page=\d+|/page/\d+/?$`)
	nonChapterPath = regexp.MustCompile(`(?i)/(login|signin|signup|register|account|profile|about|contact|privacy|terms|tos|dmca|donate|support|shop|store|merch|rss|feed|search|tag|tags|category|author|authors|blog|news|faq|help|wiki|forum|comments?)(/|$|\.)`)

	invalidFileCharsRe = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1F]+`)
	multiSpaceRe       = regexp.MustCompile(`\s+`)
	imgContentHintsRe  = regexp.MustCompile(`(?i)(page|pag|p\d+|ch\d+|ep\d+|panel|comic|manga|manhua|manhwa|hi-res|chapter|cap|00\d|\d{2,4}\.(jpg|jpeg|png|webp))`)
	cssBgURLRe         = regexp.MustCompile(`(?i)background(?:-image)?\s*:[^;]*url\(\s*['"]?([^'")\s]+)['"]?\s*\)`)
)

func NormalizeURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("el enlace está vacío")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("enlace inválido: %q", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("solo se admiten enlaces http:// o https://")
	}
	return u.String(), nil
}

func SanitizeFolderName(name, fallback string) string {
	s := strings.TrimSpace(name)
	// Quitar sufijos largos tipo " - NombreDelSitio" si el título ya es descriptivo
	if idx := strings.Index(s, " | "); idx >= 6 {
		s = s[:idx]
	}
	if idx := strings.Index(s, " — "); idx >= 6 {
		s = s[:idx]
	}
	s = invalidFileCharsRe.ReplaceAllString(s, "_")
	s = multiSpaceRe.ReplaceAllString(s, " ")
	s = strings.Trim(s, " ._")
	if len([]rune(s)) > 64 {
		s = strings.TrimRight(string([]rune(s)[:64]), " ._")
	}
	if s == "" {
		s = fallback
	}
	if s == "" {
		s = "Descarga"
	}
	return s
}

func KindDisplay(k PageKind) string {
	switch k {
	case KindChapter:
		return "CAPÍTULO / GALERÍA DE IMÁGENES"
	case KindIndex:
		return "ÍNDICE / LISTA DE CAPÍTULOS"
	case KindMixed:
		return "PÁGINA MIXTA (CAPÍTULOS + IMÁGENES)"
	default:
		return "OTRO / PÁGINA COMÚN"
	}
}

func detectBlockedReason(statusCode int, body string) string {
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return fmt.Sprintf("Acceso restringido (HTTP %d): el sitio bloquea descargas automáticas o requiere inicio de sesión.", statusCode)
	}
	if statusCode == http.StatusTooManyRequests {
		return "El sitio limitó temporalmente las solicitudes (HTTP 429). Esperá unos minutos antes de reintentar."
	}
	low := strings.ToLower(body)
	antiBotMarkers := []string{
		"cf-turnstile",
		"cf-challenge",
		"challenge-platform",
		"attention required! | cloudflare",
		"just a moment...",
		"verify you are human",
		"g-recaptcha",
		"h-captcha",
		"checking your browser before accessing",
	}
	for _, m := range antiBotMarkers {
		if strings.Contains(low, m) {
			return "El sitio muestra una verificación anti-bot / CAPTCHA (Cloudflare o similar); por seguridad no se puede saltear automáticamente."
		}
	}
	if statusCode >= 400 {
		return fmt.Sprintf("El servidor respondió HTTP %d.", statusCode)
	}
	return ""
}

// InspectURL descarga el HTML de la URL y clasifica si corresponde a un capítulo,
// a un índice de capítulos, a una página mixta o a otro tipo de página.
func InspectURL(ctx context.Context, rawURL string) (Inspection, error) {
	norm, err := NormalizeURL(rawURL)
	if err != nil {
		return Inspection{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, norm, nil)
	if err != nil {
		return Inspection{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "es-AR,es;q=0.9,en;q=0.8")

	resp, err := httpClient.Do(req)
	if err != nil {
		return Inspection{}, fmt.Errorf("no se pudo conectar con el enlace: %w", err)
	}
	defer resp.Body.Close()

	// Limitar lectura HTML a 12 MB
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 12*1024*1024))
	if err != nil {
		return Inspection{}, fmt.Errorf("error leyendo la página: %w", err)
	}
	bodyStr := string(bodyBytes)
	finalURL := norm
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}

	if reason := detectBlockedReason(resp.StatusCode, bodyStr); reason != "" {
		return Inspection{
			URL:           norm,
			FinalURL:      finalURL,
			Kind:          KindOther,
			KindReason:    reason,
			BlockedReason: reason,
		}, nil
	}

	// Si el enlace apunta directamente a una sola imagen (ej: https://.../001.jpg)
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "image/") {
		u, _ := url.Parse(finalURL)
		base := "Imagen_Directa"
		if u != nil {
			base = SanitizeFolderName(strings.TrimSuffix(path.Base(u.Path), path.Ext(u.Path)), base)
		}
		return Inspection{
			URL:             norm,
			FinalURL:        finalURL,
			Title:           base,
			SuggestedFolder: base,
			Kind:            KindChapter,
			KindReason:      "Enlace directo a una imagen.",
			Images: []ImageCandidate{
				{URL: finalURL, DOMOrder: 0, Score: 100, InMain: true, PathGroup: pathGroupOf(finalURL)},
			},
		}, nil
	}

	ins := InspectHTML(finalURL, bodyStr)
	ins.URL = norm
	return ins, nil
}

func isDirectImageURL(u string) bool {
	parsed, err := url.Parse(u)
	if err != nil {
		return false
	}
	ext := strings.ToLower(path.Ext(parsed.Path))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".bmp", ".avif":
		return true
	}
	return false
}

func isNonHTMLAssetURL(u string) bool {
	parsed, err := url.Parse(u)
	if err != nil {
		return true
	}
	ext := strings.ToLower(path.Ext(parsed.Path))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".svg", ".ico", ".bmp", ".avif",
		".zip", ".rar", ".cbz", ".cbr", ".7z", ".pdf", ".epub", ".mp4", ".webm",
		".mp3", ".wav", ".css", ".js", ".json", ".xml", ".rss", ".kra", ".psd", ".xcf", ".torrent":
		return true
	}
	return false
}

func pathGroupOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	dir := path.Dir(u.Path)
	return strings.ToLower(u.Host) + dir
}

func resolveRef(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(strings.ToLower(ref), "data:") ||
		strings.HasPrefix(strings.ToLower(ref), "javascript:") ||
		strings.HasPrefix(strings.ToLower(ref), "mailto:") ||
		strings.HasPrefix(ref, "#") {
		return ""
	}
	parsed, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	resolved := base.ResolveReference(parsed)
	resolved.Fragment = ""
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return ""
	}
	return resolved.String()
}

func pickLargestSrcset(srcset string) string {
	bestURL := ""
	bestWeight := -1.0
	for _, part := range strings.Split(srcset, ",") {
		fields := strings.Fields(strings.TrimSpace(part))
		if len(fields) == 0 {
			continue
		}
		cand := fields[0]
		if strings.HasPrefix(strings.ToLower(cand), "data:") {
			continue
		}
		weight := 1.0
		if len(fields) >= 2 {
			desc := strings.ToLower(fields[1])
			if strings.HasSuffix(desc, "w") {
				if v, err := strconv.ParseFloat(strings.TrimSuffix(desc, "w"), 64); err == nil {
					weight = v
				}
			} else if strings.HasSuffix(desc, "x") {
				if v, err := strconv.ParseFloat(strings.TrimSuffix(desc, "x"), 64); err == nil {
					weight = v * 1000.0
				}
			}
		}
		if weight > bestWeight {
			bestWeight = weight
			bestURL = cand
		}
	}
	return bestURL
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func collectNodeText(n *html.Node) string {
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			sb.WriteString(cur.Data)
			sb.WriteByte(' ')
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && (c.Data == "script" || c.Data == "style") {
				continue
			}
			walk(c)
		}
	}
	walk(n)
	return strings.TrimSpace(multiSpaceRe.ReplaceAllString(sb.String(), " "))
}

func collectAnchorImgFallback(n *html.Node) string {
	var res string
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if res != "" {
			return
		}
		if cur.Type == html.ElementNode && cur.Data == "img" {
			if alt := getAttr(cur, "alt"); alt != "" {
				res = alt
				return
			}
			if title := getAttr(cur, "title"); title != "" {
				res = title
				return
			}
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.TrimSpace(res)
}

func isJunkImageCandidate(imgURL, clsID, alt string, wAttr, hAttr int, inChrome, inMain bool) bool {
	lowURL := strings.ToLower(imgURL)
	parsed, err := url.Parse(lowURL)
	if err != nil {
		return true
	}
	ext := path.Ext(parsed.Path)
	if ext == ".svg" || ext == ".ico" {
		return true
	}
	// Si HTML declara dimensiones explícitas diminutas, descartar antes de descargar
	if (wAttr > 0 && wAttr < 160) || (hAttr > 0 && hAttr < 140) {
		return true
	}
	if wAttr > 0 && hAttr > 0 && float64(wAttr)/float64(hAttr) > 3.5 && hAttr < 260 {
		return true
	}
	if inChrome && !inMain {
		return true
	}
	haystack := lowURL + " " + strings.ToLower(clsID) + " " + strings.ToLower(alt)
	for _, kw := range junkImageKeywords {
		if strings.Contains(haystack, kw) {
			return true
		}
	}
	return false
}

func chapterPatternKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	dir := path.Dir(u.Path)
	base := path.Base(u.Path)
	// Normalizar la parte numérica + slug del nombre de archivo (ej: ep06_The-Potion-Contest.html -> ep{N}_*.html)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if loc := digitsRunRe.FindStringIndex(stem); loc != nil {
		prefix := stem[:loc[0]]
		rest := stem[loc[1]:]
		if len(rest) > 2 {
			rest = "_*"
		}
		stem = prefix + "{N}" + rest
	}
	normDir := digitsRunRe.ReplaceAllString(dir, "{N}")
	return strings.ToLower(u.Host) + normDir + "/" + strings.ToLower(stem) + strings.ToLower(ext)
}

func extractChapterNumber(linkURL, title string) (float64, bool, int) {
	// Retornar (num, found, strengthScore)
	if m := chapterURLRe.FindStringSubmatch(linkURL); len(m) >= 3 {
		numStr := strings.ReplaceAll(strings.ReplaceAll(m[2], "_", "."), "-", ".")
		if v, err := strconv.ParseFloat(numStr, 64); err == nil {
			return v, true, 48
		}
	}
	if m := chapterTextRe.FindStringSubmatch(title); len(m) >= 3 {
		numStr := strings.ReplaceAll(m[2], ",", ".")
		if v, err := strconv.ParseFloat(numStr, 64); err == nil {
			return v, true, 44
		}
	}
	if u, err := url.Parse(linkURL); err == nil {
		if m := trailingNumRe.FindStringSubmatch(u.Path); len(m) >= 2 {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil {
				return v, true, 24
			}
		}
	}
	return 0, false, 0
}

type rawImgRec struct {
	URL        string
	Alt        string
	ClsID      string
	AnchorHref string
	WAttr      int
	HAttr      int
	InChrome   bool
	InMain     bool
	DOMOrder   int
}

type rawLinkRec struct {
	URL      string
	Title    string
	InChrome bool
	InMain   bool
	DOMOrder int
}

// InspectHTML analiza un documento HTML ya descargado sin realizar tráfico de red.
func InspectHTML(pageURL, htmlStr string) Inspection {
	baseURL, err := url.Parse(pageURL)
	if err != nil {
		return Inspection{URL: pageURL, FinalURL: pageURL, Kind: KindOther, KindReason: "URL inválida"}
	}

	doc, err := html.Parse(strings.NewReader(htmlStr))
	if err != nil {
		return Inspection{URL: pageURL, FinalURL: pageURL, Kind: KindOther, KindReason: "No se pudo parsear el HTML"}
	}

	var pageTitle, h1Title string
	var rawImgs []rawImgRec
	var rawLinks []rawLinkRec
	proseChars := 0
	orderCounter := 0

	type walkState struct {
		inChrome          bool
		inMain            bool
		anchorHref        string
		anchorIsDirectImg bool
		pictureBestSrc    string
	}

	var walk func(n *html.Node, st walkState)
	walk = func(n *html.Node, st walkState) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if tag == "script" || tag == "style" || tag == "noscript" || tag == "template" {
				return
			}
			clsID := getAttr(n, "class") + " " + getAttr(n, "id")
			nextSt := st

			switch tag {
			case "header", "footer", "nav", "aside":
				nextSt.inChrome = true
			case "main", "article":
				nextSt.inMain = true
				nextSt.inChrome = false
			case "picture":
				// Inspeccionar <source srcset="..."> dentro de <picture> (muy usado para WebP moderno)
				bestPic := ""
				for sc := n.FirstChild; sc != nil; sc = sc.NextSibling {
					if sc.Type == html.ElementNode && strings.EqualFold(sc.Data, "source") {
						tp := strings.ToLower(getAttr(sc, "type"))
						if strings.Contains(tp, "avif") {
							continue
						}
						ss := getAttr(sc, "data-srcset")
						if ss == "" {
							ss = getAttr(sc, "srcset")
						}
						if cand := pickLargestSrcset(ss); cand != "" {
							bestPic = cand
							if strings.Contains(tp, "webp") || strings.Contains(tp, "png") || strings.Contains(tp, "jpeg") {
								break
							}
						}
					}
				}
				nextSt.pictureBestSrc = bestPic
			}
			if clsID != " " {
				if mainContainerRe.MatchString(clsID) {
					nextSt.inMain = true
					nextSt.inChrome = false
				} else if chromeContainerRe.MatchString(clsID) && !nextSt.inMain {
					nextSt.inChrome = true
				}
			}

			// Soportar galerías que cargan páginas con CSS background-image: url(...) dentro de contenido principal
			if styleAttr := getAttr(n, "style"); styleAttr != "" && nextSt.inMain && !nextSt.inChrome {
				if m := cssBgURLRe.FindStringSubmatch(styleAttr); len(m) >= 2 {
					if resolved := resolveRef(baseURL, m[1]); resolved != "" {
						orderCounter++
						rawImgs = append(rawImgs, rawImgRec{
							URL:      resolved,
							ClsID:    clsID,
							InChrome: nextSt.inChrome,
							InMain:   nextSt.inMain,
							DOMOrder: orderCounter,
						})
					}
				}
			}

			if tag == "title" && pageTitle == "" {
				pageTitle = collectNodeText(n)
			}
			if tag == "h1" && h1Title == "" {
				if t := collectNodeText(n); t != "" {
					h1Title = t
				}
			}
			if tag == "p" && !nextSt.inChrome {
				proseChars += len([]rune(collectNodeText(n)))
			}

			if tag == "a" {
				if href := resolveRef(baseURL, getAttr(n, "href")); href != "" {
					nextSt.anchorHref = href
					nextSt.anchorIsDirectImg = isDirectImageURL(href)
					orderCounter++
					if nextSt.anchorIsDirectImg {
						// Un <a href="...jpg"> directo también es candidato de imagen full-res
						rawImgs = append(rawImgs, rawImgRec{
							URL:      href,
							Alt:      collectNodeText(n),
							ClsID:    clsID,
							InChrome: nextSt.inChrome,
							InMain:   nextSt.inMain,
							DOMOrder: orderCounter,
						})
					} else if !isNonHTMLAssetURL(href) {
						title := collectNodeText(n)
						if title == "" {
							title = getAttr(n, "title")
						}
						if title == "" {
							title = collectAnchorImgFallback(n)
						}
						rawLinks = append(rawLinks, rawLinkRec{
							URL:      href,
							Title:    title,
							InChrome: nextSt.inChrome,
							InMain:   nextSt.inMain,
							DOMOrder: orderCounter,
						})
					}
				}
			}

			if tag == "img" {
				candSrc := ""
				for _, attrName := range []string{
					"data-original", "data-full-src", "data-hi-res-src", "data-webp",
					"data-lazy-src", "data-src", "data-url", "data-img", "data-echo",
				} {
					if v := getAttr(n, attrName); v != "" && !strings.HasPrefix(strings.ToLower(v), "data:") {
						candSrc = v
						break
					}
				}
				if candSrc == "" {
					if ss := getAttr(n, "data-srcset"); ss != "" {
						candSrc = pickLargestSrcset(ss)
					}
				}
				if candSrc == "" {
					if ss := getAttr(n, "srcset"); ss != "" {
						candSrc = pickLargestSrcset(ss)
					}
				}
				if candSrc == "" {
					if s := getAttr(n, "src"); s != "" && !strings.HasPrefix(strings.ToLower(s), "data:") {
						candSrc = s
					}
				}
				if candSrc == "" && nextSt.pictureBestSrc != "" {
					candSrc = nextSt.pictureBestSrc
				}
				// Si está envuelto en un <a href="imagen-grande.jpg/webp">, preferir la versión full-res
				resolved := resolveRef(baseURL, candSrc)
				if nextSt.anchorIsDirectImg && nextSt.anchorHref != "" {
					resolved = nextSt.anchorHref
				}
				if resolved != "" {
					wAttr, _ := strconv.Atoi(strings.TrimSuffix(getAttr(n, "width"), "px"))
					hAttr, _ := strconv.Atoi(strings.TrimSuffix(getAttr(n, "height"), "px"))
					orderCounter++
					aHref := nextSt.anchorHref
					if nextSt.anchorIsDirectImg {
						aHref = ""
					}
					rawImgs = append(rawImgs, rawImgRec{
						URL:        resolved,
						Alt:        getAttr(n, "alt"),
						ClsID:      clsID,
						AnchorHref: aHref,
						WAttr:      wAttr,
						HAttr:      hAttr,
						InChrome:   nextSt.inChrome,
						InMain:     nextSt.inMain,
						DOMOrder:   orderCounter,
					})
				}
			}

			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c, nextSt)
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, st)
		}
	}
	walk(doc, walkState{})

	// 1. Discriminar enlaces de capítulos / episodios
	chapters := extractChapterLinks(baseURL, pageURL, rawLinks)
	chapURLSet := make(map[string]bool, len(chapters))
	for _, ch := range chapters {
		chapURLSet[ch.URL] = true
	}

	// 2. Discriminar imágenes de contenido vs íconos/banners/miniaturas de índice
	seenImg := map[string]bool{}
	var images []ImageCandidate
	rejectedCount := 0
	chapterThumbCount := 0

	for _, r := range rawImgs {
		if seenImg[r.URL] {
			continue
		}
		// Si esta imagen es simplemente la portada clickeable de un capítulo del índice, no es página de lectura
		if r.AnchorHref != "" && chapURLSet[r.AnchorHref] {
			chapterThumbCount++
			rejectedCount++
			seenImg[r.URL] = true
			continue
		}
		if isJunkImageCandidate(r.URL, r.ClsID, r.Alt, r.WAttr, r.HAttr, r.InChrome, r.InMain) {
			rejectedCount++
			seenImg[r.URL] = true
			continue
		}
		score := 50
		if r.InMain {
			score += 20
		}
		if imgContentHintsRe.MatchString(r.URL) {
			score += 18
		}
		if r.WAttr >= 500 || r.HAttr >= 500 {
			score += 15
		}
		if r.AnchorHref != "" {
			// Imagen clickeable hacia otra página HTML (no un capítulo detectado) -> ligera penalización
			score -= 10
		}
		seenImg[r.URL] = true
		images = append(images, ImageCandidate{
			URL:        r.URL,
			Alt:        r.Alt,
			AnchorHref: r.AnchorHref,
			DOMOrder:   r.DOMOrder,
			Score:      score,
			InMain:     r.InMain,
			PathGroup:  pathGroupOf(r.URL),
		})
	}

	// 3. Clasificar el tipo de página
	bestTitle := h1Title
	if bestTitle == "" {
		bestTitle = pageTitle
	}
	kind, reason := classifyPage(pageURL, bestTitle, proseChars, images, chapters, chapterThumbCount)

	fallbackSlug := strings.TrimSuffix(path.Base(baseURL.Path), path.Ext(baseURL.Path))
	if fallbackSlug == "" || fallbackSlug == "/" || strings.EqualFold(fallbackSlug, "index") {
		fallbackSlug = baseURL.Host
	}

	return Inspection{
		URL:               pageURL,
		FinalURL:          pageURL,
		Title:             bestTitle,
		SuggestedFolder:   SanitizeFolderName(bestTitle, SanitizeFolderName(fallbackSlug, "Capitulo")),
		Kind:              kind,
		KindReason:        reason,
		Images:            images,
		RejectedImgCount:  rejectedCount,
		ChapterThumbCount: chapterThumbCount,
		Chapters:          chapters,
	}
}

func extractChapterLinks(baseURL *url.URL, pageURL string, rawLinks []rawLinkRec) []ChapterLink {
	baseHost := strings.ToLower(strings.TrimPrefix(baseURL.Host, "www."))
	normPage := strings.TrimRight(pageURL, "/")

	bestByURL := map[string]ChapterLink{}
	for _, rl := range rawLinks {
		if strings.TrimRight(rl.URL, "/") == normPage {
			continue
		}
		u, err := url.Parse(rl.URL)
		if err != nil {
			continue
		}
		host := strings.ToLower(strings.TrimPrefix(u.Host, "www."))
		if host != baseHost {
			continue
		}
		if nonChapterPath.MatchString(u.Path) {
			continue
		}
		if paginationRe.MatchString(rl.Title) || paginationRe.MatchString(rl.URL) {
			continue
		}

		num, hasNum, matchPts := extractChapterNumber(rl.URL, rl.Title)
		if matchPts == 0 {
			continue
		}
		score := matchPts
		if rl.InMain {
			score += 15
		}
		if rl.InChrome && !rl.InMain {
			score -= 35
		}
		if score < 24 {
			continue
		}

		title := strings.TrimSpace(rl.Title)
		if title == "" {
			title = strings.TrimSuffix(path.Base(u.Path), path.Ext(u.Path))
			title = strings.ReplaceAll(strings.ReplaceAll(title, "_", " "), "-", " ")
		}

		cand := ChapterLink{
			Title:    title,
			URL:      rl.URL,
			Number:   num,
			HasNum:   hasNum,
			DOMOrder: rl.DOMOrder,
			Score:    score,
			Pattern:  chapterPatternKey(rl.URL),
		}
		if prev, ok := bestByURL[rl.URL]; !ok || cand.Score > prev.Score || (cand.Score == prev.Score && len(cand.Title) > len(prev.Title)) {
			bestByURL[rl.URL] = cand
		}
	}

	if len(bestByURL) == 0 {
		return nil
	}

	// Agrupar por patrón estructural de URL para quedarnos con la serie principal de capítulos
	clusters := map[string][]ChapterLink{}
	for _, ch := range bestByURL {
		clusters[ch.Pattern] = append(clusters[ch.Pattern], ch)
	}

	var bestCluster []ChapterLink
	bestClusterScore := -1
	for _, list := range clusters {
		sumScore := 0
		for _, item := range list {
			sumScore += item.Score
		}
		// Priorizar clusters con >= 3 capítulos y alto puntaje promedio
		if len(list) > len(bestCluster) || (len(list) == len(bestCluster) && sumScore > bestClusterScore) {
			bestCluster = list
			bestClusterScore = sumScore
		}
	}

	if len(bestCluster) < 2 {
		return nil
	}

	// Verificar que el cluster tenga al menos 2 números de capítulo DISTINTOS
	// (evita que variantes del mismo capítulo como ep06__hd y ep06__sbs cuenten como índice)
	distinctNums := map[float64]bool{}
	numCount := 0
	for _, ch := range bestCluster {
		if ch.HasNum {
			numCount++
			distinctNums[ch.Number] = true
		}
	}
	if numCount >= 2 && len(distinctNums) < 2 {
		return nil
	}

	// Si hay múltiples enlaces al mismo número de capítulo (ej: versión normal vs __hd), conservar el de URL más corta/limpia
	if numCount >= 2 && len(distinctNums) < len(bestCluster) {
		byNum := map[float64]ChapterLink{}
		var noNum []ChapterLink
		for _, ch := range bestCluster {
			if !ch.HasNum {
				noNum = append(noNum, ch)
				continue
			}
			prev, ok := byNum[ch.Number]
			if !ok || len(ch.URL) < len(prev.URL) {
				byNum[ch.Number] = ch
			}
		}
		bestCluster = noNum
		for _, ch := range byNum {
			bestCluster = append(bestCluster, ch)
		}
	}

	// Ordenar naturalmente por número de capítulo (1, 2, 3...)
	if float64(numCount)/float64(len(bestCluster)) >= 0.7 {
		sort.Slice(bestCluster, func(i, j int) bool {
			if bestCluster[i].HasNum && bestCluster[j].HasNum && bestCluster[i].Number != bestCluster[j].Number {
				return bestCluster[i].Number < bestCluster[j].Number
			}
			return config.NaturalLess(bestCluster[i].Title, bestCluster[j].Title)
		})
	} else {
		sort.Slice(bestCluster, func(i, j int) bool {
			return bestCluster[i].DOMOrder < bestCluster[j].DOMOrder
		})
	}
	return bestCluster
}

func hasSequentialImageFiles(images []ImageCandidate) (maxSameDir int, sequentialCount int) {
	dirCounts := map[string]int{}
	seqNums := map[string]map[int]bool{}
	for _, img := range images {
		dirCounts[img.PathGroup]++
		if dirCounts[img.PathGroup] > maxSameDir {
			maxSameDir = dirCounts[img.PathGroup]
		}
		if u, err := url.Parse(img.URL); err == nil {
			base := path.Base(u.Path)
			nums := digitsRunRe.FindAllString(base, -1)
			if len(nums) > 0 {
				if v, err := strconv.Atoi(nums[len(nums)-1]); err == nil {
					if seqNums[img.PathGroup] == nil {
						seqNums[img.PathGroup] = map[int]bool{}
					}
					seqNums[img.PathGroup][v] = true
				}
			}
		}
	}
	for _, m := range seqNums {
		if len(m) > sequentialCount {
			sequentialCount = len(m)
		}
	}
	return maxSameDir, sequentialCount
}

func classifyPage(pageURL, title string, proseChars int, images []ImageCandidate, chapters []ChapterLink, chapterThumbCount int) (PageKind, string) {
	lowTitle := strings.ToLower(title)
	if strings.Contains(lowTitle, "404") || strings.Contains(lowTitle, "not found") || strings.Contains(lowTitle, "no encontrada") {
		return KindOther, "La página parece un error 404 / no encontrada."
	}

	nImg := len(images)
	nCh := len(chapters)
	maxSameDir, seqImgs := hasSequentialImageFiles(images)
	_, urlLooksLikeChapter, _ := extractChapterNumber(pageURL, title)
	isInfoRoute := nonChapterPath.MatchString(pageURL)

	if nCh >= 3 && (nImg < 3 || chapterThumbCount >= 3 || nCh >= nImg*2) {
		return KindIndex, fmt.Sprintf("Se detectaron %d enlaces secuenciales de capítulos (y %d portadas/miniaturas de índice).", nCh, chapterThumbCount)
	}
	if nCh >= 3 && nImg >= 3 {
		return KindMixed, fmt.Sprintf("Se detectaron %d enlaces de capítulos y también %d imágenes de contenido en la misma página.", nCh, nImg)
	}
	// Discriminar capítulo/galería real vs página informativa/artículo con mucho texto y 1-2 fotos sueltas
	if nImg >= 3 && (maxSameDir >= 3 || seqImgs >= 3 || urlLooksLikeChapter || proseChars < 2400) {
		return KindChapter, fmt.Sprintf("Se detectaron %d imágenes candidatas de contenido (secuencia de capítulo o galería).", nImg)
	}
	if nImg >= 1 && !isInfoRoute && (urlLooksLikeChapter || seqImgs >= 2 || proseChars < 750) {
		return KindChapter, fmt.Sprintf("Se detectaron %d imágenes principales de contenido.", nImg)
	}
	if nCh == 2 && !urlLooksLikeChapter {
		return KindIndex, "Se detectaron 2 posibles enlaces de capítulos/episodios."
	}
	if nImg > 0 {
		return KindOther, fmt.Sprintf("Parece una página informativa/artículo común (%d caracteres de texto), no un capítulo de cómic (tiene %d imágenes sueltas).", proseChars, nImg)
	}
	return KindOther, "No se detectaron suficientes imágenes de capítulo ni una lista de episodios (puede requerir JavaScript o no ser un cómic)."
}

// ParseRangeSelection convierte una expresión tipo "1-5", "1,3,8-10" o "todo" en índices 0-based ordenados.
func ParseRangeSelection(spec string, total int) ([]int, error) {
	if total <= 0 {
		return nil, fmt.Errorf("no hay elementos para seleccionar")
	}
	s := strings.ToLower(strings.TrimSpace(spec))
	if s == "" || s == "all" || s == "todo" || s == "todos" || s == "*" {
		out := make([]int, total)
		for i := 0; i < total; i++ {
			out[i] = i
		}
		return out, nil
	}

	picked := map[int]bool{}
	for _, token := range strings.Split(s, ",") {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		if a, b, ok := strings.Cut(token, "-"); ok {
			start, err1 := strconv.Atoi(strings.TrimSpace(a))
			end, err2 := strconv.Atoi(strings.TrimSpace(b))
			if err1 != nil || err2 != nil || start < 1 || end < 1 {
				return nil, fmt.Errorf("rango inválido: %q", token)
			}
			if start > end {
				start, end = end, start
			}
			for n := start; n <= end && n <= total; n++ {
				picked[n-1] = true
			}
		} else {
			n, err := strconv.Atoi(token)
			if err != nil || n < 1 || n > total {
				return nil, fmt.Errorf("número fuera de rango (1-%d): %q", total, token)
			}
			picked[n-1] = true
		}
	}

	if len(picked) == 0 {
		return nil, fmt.Errorf("no se seleccionó ningún elemento válido")
	}
	out := make([]int, 0, len(picked))
	for idx := range picked {
		out = append(out, idx)
	}
	sort.Ints(out)
	return out, nil
}

type fetchedImage struct {
	cand   ImageCandidate
	data   []byte
	format string
	ext    string
	width  int
	height int
}

func NormalizeConvertFormat(f string) string {
	switch strings.ToLower(strings.TrimSpace(f)) {
	case "png":
		return "png"
	case "keep", "original", "orig":
		return "keep"
	default:
		return "jpg"
	}
}

// ConvertImageBytes convierte una imagen (ej. WebP, BMP, GIF, PNG/JPG) a JPG de alta calidad
// o PNG sin pérdida. Si ya está en el formato destino, conserva los bytes originales intactos.
func ConvertImageBytes(data []byte, origFormat, targetFormat string, jpegQuality int) ([]byte, string, bool, error) {
	tf := NormalizeConvertFormat(targetFormat)
	origFmt := strings.ToLower(strings.TrimSpace(origFormat))
	if tf == "keep" {
		return data, extFromFormat(origFmt, ""), false, nil
	}
	if tf == "jpg" && origFmt == "jpeg" {
		return data, ".jpg", false, nil
	}
	if tf == "png" && origFmt == "png" {
		return data, ".png", false, nil
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", false, fmt.Errorf("error decodificando imagen (%s): %w", origFmt, err)
	}

	var buf bytes.Buffer
	if tf == "png" {
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		if err := enc.Encode(&buf, img); err != nil {
			return nil, "", false, err
		}
		return buf.Bytes(), ".png", true, nil
	}

	// Para JPG: aplanar sobre fondo blanco (evita fondos negros si el WebP/PNG tenía transparencia)
	b := img.Bounds()
	rgb := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgb, rgb.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(rgb, rgb.Bounds(), img, b.Min, draw.Over)

	if jpegQuality <= 0 || jpegQuality > 100 {
		jpegQuality = 95
	}
	if err := jpeg.Encode(&buf, rgb, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, "", false, err
	}
	return buf.Bytes(), ".jpg", true, nil
}

// ConvertLocalWebPInDir convierte todos los archivos .webp existentes dentro de rootDir
// (y subcarpetas de capítulos) a PNG sin pérdida o JPG de alta calidad (95%).
func ConvertLocalWebPInDir(rootDir, targetFormat string, jpegQuality int, deleteOriginal bool) (converted, skipped, failed int, err error) {
	tf := NormalizeConvertFormat(targetFormat)
	if tf == "keep" {
		tf = "jpg"
	}
	if jpegQuality <= 0 || jpegQuality > 100 {
		jpegQuality = 95
	}

	err = filepath.WalkDir(rootDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".webp") {
			return nil
		}
		raw, rErr := os.ReadFile(p)
		if rErr != nil {
			failed++
			return nil
		}
		outBytes, outExt, _, cErr := ConvertImageBytes(raw, "webp", tf, jpegQuality)
		if cErr != nil {
			failed++
			return nil
		}
		outPath := strings.TrimSuffix(p, filepath.Ext(p)) + outExt
		if _, statErr := os.Stat(outPath); statErr == nil && !deleteOriginal {
			skipped++
			return nil
		}
		if wErr := os.WriteFile(outPath, outBytes, 0o644); wErr != nil {
			failed++
			return nil
		}
		if deleteOriginal {
			_ = os.Remove(p)
		}
		converted++
		return nil
	})
	return converted, skipped, failed, err
}

func extFromFormat(format, rawURL string) string {
	switch strings.ToLower(format) {
	case "jpeg":
		return ".jpg"
	case "png":
		return ".png"
	case "webp":
		return ".webp"
	case "bmp":
		return ".bmp"
	case "gif":
		return ".gif"
	}
	if u, err := url.Parse(rawURL); err == nil {
		ext := strings.ToLower(path.Ext(u.Path))
		if config.ImageExtensions[ext] {
			return ext
		}
	}
	return ".jpg"
}

func fetchImageBytes(ctx context.Context, imgURL, referer string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imgURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	// No anunciar image/avif para que los CDNs sirvan WebP/PNG/JPEG decodificables nativamente
	req.Header.Set("Accept", "image/webp,image/png,image/jpeg,image/gif,*/*;q=0.8")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// Tope razonable de 25 MB por imagen
	data, err := io.ReadAll(io.LimitReader(resp.Body, 25*1024*1024))
	if err != nil {
		return nil, err
	}
	return data, nil
}

func medianInt(vals []int) int {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]int(nil), vals...)
	sort.Ints(cp)
	return cp[len(cp)/2]
}

// filterDominantSequence descarta miniaturas/promos sueltas de otro directorio/host
// que tienen un ancho mucho menor que la secuencia dominante de páginas del capítulo.
func filterDominantSequence(items []fetchedImage) ([]fetchedImage, int) {
	if len(items) < 4 {
		return items, 0
	}
	groups := map[string][]int{}
	for _, it := range items {
		groups[it.cand.PathGroup] = append(groups[it.cand.PathGroup], it.width)
	}
	domGroup := ""
	domCount := 0
	for g, ws := range groups {
		if len(ws) > domCount {
			domGroup = g
			domCount = len(ws)
		}
	}
	if domCount < 3 || float64(domCount)/float64(len(items)) < 0.60 {
		return items, 0
	}
	medW := medianInt(groups[domGroup])
	if medW < 400 {
		return items, 0
	}

	kept := make([]fetchedImage, 0, len(items))
	dropped := 0
	for _, it := range items {
		if it.cand.PathGroup != domGroup && float64(it.width) < float64(medW)*0.55 {
			dropped++
			continue
		}
		kept = append(kept, it)
	}
	return kept, dropped
}

// DownloadInspectionImages descarga las imágenes filtradas de un Inspection dentro de entrada\<folderName>\.
func DownloadInspectionImages(ctx context.Context, ins Inspection, inputRoot, folderName string, opts DownloadOptions) (DownloadResult, error) {
	if opts.MinWidth <= 0 {
		opts.MinWidth = 300
	}
	if opts.MinHeight <= 0 {
		opts.MinHeight = 250
	}
	if opts.MinBytes <= 0 {
		opts.MinBytes = 12 * 1024
	}
	if opts.Delay <= 0 {
		opts.Delay = 120 * time.Millisecond
	}

	safeFolder := SanitizeFolderName(folderName, ins.SuggestedFolder)
	destDir := filepath.Join(inputRoot, safeFolder)
	res := DownloadResult{
		FolderName: safeFolder,
		DestDir:    destDir,
	}

	if len(ins.Images) == 0 {
		return res, fmt.Errorf("no hay imágenes candidatas para descargar en esta página")
	}

	var kept []fetchedImage
	total := len(ins.Images)

	for i, cand := range ins.Images {
		if ctx.Err() != nil {
			break
		}
		data, err := fetchImageBytes(ctx, cand.URL, ins.FinalURL)
		if err != nil {
			res.Failed++
			if opts.OnProgress != nil {
				opts.OnProgress(i+1, total, len(kept), res.Skipped, "error descarga: "+path.Base(cand.URL))
			}
			continue
		}

		cfgImg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			res.Skipped++
			if opts.OnProgress != nil {
				opts.OnProgress(i+1, total, len(kept), res.Skipped, "descartado (no es imagen válida)")
			}
			continue
		}

		w, h := cfgImg.Width, cfgImg.Height
		skip := false
		if opts.StrictChapterMode {
			if len(data) < opts.MinBytes || w < opts.MinWidth || h < opts.MinHeight {
				skip = true
			} else if float64(w)/math.Max(1, float64(h)) > 3.2 && h < 320 {
				// Banner horizontal publicitario
				skip = true
			} else if w == h && w < 380 {
				// Avatar / ícono cuadrado chico
				skip = true
			}
		} else {
			// Modo permisivo: solo descartar píxeles de tracking o íconos minúsculos
			if w < 120 || h < 120 || len(data) < 3000 {
				skip = true
			}
		}

		if skip {
			res.Skipped++
		} else {
			cand.Width = w
			cand.Height = h
			cand.SizeBytes = len(data)
			kept = append(kept, fetchedImage{
				cand:   cand,
				data:   data,
				format: format,
				ext:    extFromFormat(format, cand.URL),
				width:  w,
				height: h,
			})
		}

		if opts.OnProgress != nil {
			opts.OnProgress(i+1, total, len(kept), res.Skipped, fmt.Sprintf("%dx%d", w, h))
		}
		if i+1 < total && opts.Delay > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(opts.Delay):
			}
		}
	}

	if opts.StrictChapterMode {
		var seqDropped int
		kept, seqDropped = filterDominantSequence(kept)
		res.Skipped += seqDropped
	}

	if len(kept) == 0 {
		return res, fmt.Errorf("todas las imágenes encontradas (%d) fueron descartadas por ser muy chicas o banners; probá el modo permisivo", res.Skipped+res.Failed)
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return res, fmt.Errorf("no se pudo crear la carpeta %s: %w", destDir, err)
	}

	targetFmt := NormalizeConvertFormat(opts.ConvertFormat)
	jpegQ := opts.JPEGQuality
	if jpegQ <= 0 || jpegQ > 100 {
		jpegQ = 95
	}

	for idx, it := range kept {
		outBytes, outExt, didConv, convErr := ConvertImageBytes(it.data, it.format, targetFmt, jpegQ)
		if convErr != nil {
			// Fallback seguro: guardar original si fallara una re-codificación atípica
			outBytes = it.data
			outExt = it.ext
			didConv = false
		}
		fname := fmt.Sprintf("%03d%s", idx+1, outExt)
		outPath := filepath.Join(destDir, fname)
		if err := os.WriteFile(outPath, outBytes, 0o644); err != nil {
			res.Failed++
			continue
		}
		res.Saved++
		if didConv {
			res.Converted++
		}
		res.Files = append(res.Files, outPath)
	}
	return res, nil
}
