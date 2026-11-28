package downloader

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

// FindLocalBrowser busca Microsoft Edge o Google Chrome en las rutas estándar de Windows
// sin escanear carpetas personales ni raíces de disco.
func FindLocalBrowser() string {
	for _, bin := range []string{"msedge", "chrome", "chromium"} {
		if p, err := exec.LookPath(bin); err == nil && p != "" {
			return p
		}
	}

	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("LocalAppData"), "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("LocalAppData"), "BraveSoftware", "Brave-Browser", "Application", "brave.exe"),
	}
	for _, p := range candidates {
		if p == "" || strings.HasPrefix(p, `\`) {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// InspectURLWithBrowser abre la URL en Edge/Chrome headless estándar (perfil temporal limpio),
// espera el renderizado JS y el lazy-load al scrollear, y pasa el DOM final al discriminador HTML.
// Si detecta bloqueo, login o CAPTCHA, se detiene inmediatamente sin intentar evadir protecciones.
func InspectURLWithBrowser(ctx context.Context, rawURL string, onStatus func(string)) (Inspection, error) {
	norm, err := NormalizeURL(rawURL)
	if err != nil {
		return Inspection{}, err
	}

	browserPath := FindLocalBrowser()
	if browserPath == "" {
		return Inspection{}, fmt.Errorf("no se encontró Microsoft Edge ni Google Chrome instalado para renderizado JS")
	}

	tmpDir, err := os.MkdirTemp("", "comic-js-render-*")
	if err != nil {
		return Inspection{}, err
	}
	defer os.RemoveAll(tmpDir)

	if onStatus != nil {
		onStatus(fmt.Sprintf("Renderizando JS con %s (modo estándar)...", filepath.Base(browserPath)))
	}

	allocOpts := append([]chromedp.ExecAllocatorOption(nil), chromedp.DefaultExecAllocatorOptions[:]...)
	allocOpts = append(allocOpts,
		chromedp.ExecPath(browserPath),
		chromedp.UserDataDir(tmpDir),
		chromedp.DisableGPU,
		chromedp.Flag("mute-audio", true),
		chromedp.WindowSize(1366, 900),
	)

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, allocOpts...)
	defer cancelAlloc()

	tabCtx, cancelTab := chromedp.NewContext(allocCtx)
	defer cancelTab()

	runCtx, cancelTimeout := context.WithTimeout(tabCtx, 45*time.Second)
	defer cancelTimeout()

	if err := chromedp.Do(runCtx,
		chromedp.Navigate(norm),
		chromedp.WaitReady(chromedp.CSS("body")),
		chromedp.Sleep(1500*time.Millisecond),
	); err != nil {
		return Inspection{}, fmt.Errorf("error renderizando página con navegador local: %w", err)
	}

	finalURL, _ := chromedp.Run(runCtx, chromedp.Location())
	initialHTML, err := chromedp.Run(runCtx, chromedp.Evaluate[string](`document.documentElement ? document.documentElement.outerHTML : ""`))
	if err != nil {
		return Inspection{}, fmt.Errorf("error leyendo DOM inicial: %w", err)
	}

	if finalURL == "" {
		finalURL = norm
	}

	// Si el sitio muestra CAPTCHA / Cloudflare / verificación humana, detener inmediatamente
	if reason := detectBlockedReason(200, initialHTML); reason != "" {
		return Inspection{
			URL:           norm,
			FinalURL:      finalURL,
			Kind:          KindOther,
			KindReason:    reason,
			BlockedReason: reason,
			UsedJS:        true,
		}, nil
	}

	// Auto-scroll suave controlado desde Go para hidratar galerías estándar con loading="lazy" / IntersectionObserver
	if onStatus != nil {
		onStatus("Desplazando página para cargar imágenes diferidas (lazy-load)...")
	}
	const scrollStepJS = `(() => {
		const h = Math.max(document.body ? document.body.scrollHeight : 0, document.documentElement ? document.documentElement.scrollHeight : 0);
		const stepPx = Math.max(450, Math.floor(window.innerHeight * 0.85));
		const nextY = Math.min(window.scrollY + stepPx, h);
		window.scrollTo(0, nextY);
		return (nextY + window.innerHeight) >= (h - 20);
	})()`

	for i := 0; i < 14; i++ {
		if runCtx.Err() != nil {
			break
		}
		atBottom, sErr := chromedp.Run(runCtx, chromedp.Evaluate[bool](scrollStepJS))
		if sErr != nil {
			break
		}
		select {
		case <-runCtx.Done():
		case <-time.After(180 * time.Millisecond):
		}
		if atBottom {
			break
		}
	}
	_, _ = chromedp.Run(runCtx, chromedp.Evaluate[chromedp.Void](`window.scrollTo(0, 0)`))
	select {
	case <-runCtx.Done():
	case <-time.After(450 * time.Millisecond):
	}
	if u, uErr := chromedp.Run(runCtx, chromedp.Location()); uErr == nil && u != "" {
		finalURL = u
	}
	renderedHTML, _ := chromedp.Run(runCtx, chromedp.Evaluate[string](`document.documentElement ? document.documentElement.outerHTML : ""`))

	if renderedHTML == "" {
		renderedHTML = initialHTML
	}
	if reason := detectBlockedReason(200, renderedHTML); reason != "" {
		return Inspection{
			URL:           norm,
			FinalURL:      finalURL,
			Kind:          KindOther,
			KindReason:    reason,
			BlockedReason: reason,
			UsedJS:        true,
		}, nil
	}

	ins := InspectHTML(finalURL, renderedHTML)
	ins.URL = norm
	ins.UsedJS = true
	return ins, nil
}

// InspectURLSmart intenta primero HTML estático rápido (~0.3s).
// Si jsMode == "auto" y el HTML estático no devolvió imágenes ni capítulos (y no estuvo bloqueado),
// realiza automáticamente una pasada con Edge/Chrome headless estándar.
// jsMode acepta: "auto" (por defecto), "force" (siempre JS) o "off" (solo HTML estático).
func InspectURLSmart(ctx context.Context, rawURL, jsMode string, onStatus func(string)) (Inspection, error) {
	mode := strings.ToLower(strings.TrimSpace(jsMode))
	if mode == "" {
		mode = "auto"
	}

	if mode == "force" {
		return InspectURLWithBrowser(ctx, rawURL, onStatus)
	}

	ins, err := InspectURL(ctx, rawURL)
	if err != nil {
		return ins, err
	}
	// Nunca intentar navegador si el sitio respondió bloqueo/403/CAPTCHA
	if ins.BlockedReason != "" || mode == "off" {
		return ins, nil
	}

	needsJS := ins.Kind == KindOther || (len(ins.Images) == 0 && len(ins.Chapters) < 3)
	if !needsJS {
		return ins, nil
	}

	if FindLocalBrowser() == "" {
		return ins, nil
	}

	if onStatus != nil {
		onStatus("HTML estático sin contenido detectable -> probando renderizado JS con Edge/Chrome...")
	}
	jsIns, jsErr := InspectURLWithBrowser(ctx, ins.FinalURL, onStatus)
	if jsErr != nil {
		return ins, nil
	}
	if jsIns.BlockedReason != "" {
		return jsIns, nil
	}
	if len(jsIns.Images) > len(ins.Images) || len(jsIns.Chapters) > len(ins.Chapters) {
		return jsIns, nil
	}
	return ins, nil
}
