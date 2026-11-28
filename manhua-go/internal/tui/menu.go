package tui

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"manhua-translator/internal/config"
	"manhua-translator/internal/downloader"
	"manhua-translator/internal/pipeline"
)

const (
	cReset  = "\x1b[0m"
	cBold   = "\x1b[1m"
	cDim    = "\x1b[2m"
	cCyan   = "\x1b[36m"
	cGreen  = "\x1b[32m"
	cYellow = "\x1b[33m"
	cRed    = "\x1b[31m"
	cBlue   = "\x1b[94m"
	cWhite  = "\x1b[97m"
	cBgSel  = "\x1b[48;5;24m"
)

// Habilita soporte de colores ANSI en consolas Windows (cmd.exe y Windows Terminal)
func enableWindowsANSI() {
	hOut := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(hOut, &mode); err == nil {
		_ = windows.SetConsoleMode(hOut, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
	}
}

func clearScreen() {
	fmt.Print("\x1b[2J\x1b[H")
}

// Lee teclas de consola Windows de forma nativa (flechas ↑/↓, Enter, Esc, números y letras)
type keyEvent struct {
	vk   uint16
	char rune
}

type inputRecord struct {
	EventType uint16
	_         uint16
	KeyEvent  struct {
		KeyDown         int32
		RepeatCount     uint16
		VirtualKeyCode  uint16
		VirtualScanCode uint16
		UnicodeChar     uint16
		ControlKeyState uint32
	}
}

var (
	kernel32        = windows.NewLazySystemDLL("kernel32.dll")
	procReadConsole = kernel32.NewProc("ReadConsoleInputW")
)

func readKey() keyEvent {
	hIn := windows.Handle(os.Stdin.Fd())
	var rec inputRecord
	var read uint32
	for {
		r1, _, _ := procReadConsole.Call(
			uintptr(hIn),
			uintptr(unsafe.Pointer(&rec)),
			1,
			uintptr(unsafe.Pointer(&read)),
		)
		if r1 == 0 {
			// Fallback si stdin no es consola interactiva
			var b [1]byte
			_, _ = os.Stdin.Read(b[:])
			return keyEvent{char: rune(b[0])}
		}
		// EventType == 1 (KEY_EVENT) y KeyDown != 0
		if rec.EventType == 1 && rec.KeyEvent.KeyDown != 0 {
			return keyEvent{
				vk:   rec.KeyEvent.VirtualKeyCode,
				char: rune(rec.KeyEvent.UnicodeChar),
			}
		}
	}
}

func waitAnyKey() {
	fmt.Printf("\n  %sPresioná cualquier tecla para volver al menú...%s", cDim, cReset)
	readKey()
}

func readLinePrompt(prompt string) string {
	fmt.Print(prompt)
	scanner := bufio.NewScanner(os.Stdin)
	if scanner.Scan() {
		return strings.TrimSpace(scanner.Text())
	}
	return ""
}

func renderBar(current, total, width int) string {
	if total <= 0 {
		total = 1
	}
	ratio := float64(current) / float64(total)
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(ratio * float64(width))
	return cCyan + strings.Repeat("█", filled) + cDim + strings.Repeat("░", width-filled) + cReset
}

func langDisplay(code string) string {
	if strings.EqualFold(code, "es") {
		return "ESPAÑOL (es)"
	}
	return "ENGLISH (en)"
}

func providerDisplay(cfg config.Config) string {
	eff := config.EffectiveProvider(cfg)
	if eff == "gemini" {
		return fmt.Sprintf("%sGEMINI IA (%s)%s", cGreen, cfg.GeminiModel, cReset)
	}
	return fmt.Sprintf("%sGRATIS (sin API key)%s", cYellow, cReset)
}

func drawMainMenu(paths config.Paths, cfg config.Config, selected int) {
	clearScreen()
	chapters := config.ListInputChapters(paths)
	doneImgs, totalImgs := config.CountTranslatedImages(paths, chapters, cfg)

	fmt.Printf("%s╭──────────────────────────────────────────────────────────────────╮%s\n", cCyan, cReset)
	fmt.Printf("%s│%s  %s%sCOMIC SUITE%s  %s•  Descargador + Traductor (Go Native v1.2)%s        %s│%s\n", cCyan, cReset, cBold, cWhite, cReset, cDim, cReset, cCyan, cReset)
	fmt.Printf("%s│%s  %sWeb Downloader + OCR Chino·Coreano·Japonés + Limpieza + TTF%s     %s│%s\n", cCyan, cReset, cDim, cReset, cCyan, cReset)
	fmt.Printf("%s╰──────────────────────────────────────────────────────────────────╯%s\n\n", cCyan, cReset)

	fmt.Printf("  %sEntrada:%s   %s  (%d capítulos | %d imágenes)\n", cBold, cReset, paths.InputDir, len(chapters), totalImgs)
	fmt.Printf("  %sProgreso:%s  %d / %d traducidas   %s\n", cBold, cReset, doneImgs, totalImgs, renderBar(doneImgs, max(1, totalImgs), 22))
	fmt.Printf("  %sIdiomas:%s   %s%s%s  →  %s%s%s\n", cBold, cReset, cCyan+cBold, config.SourceLangDisplay(cfg.SourceLang), cReset, cBlue+cBold, langDisplay(cfg.TargetLang), cReset)
	fmt.Printf("  %sMotor:%s     %s\n\n", cBold, cReset, providerDisplay(cfg))

	options := []struct {
		key   string
		label string
	}{
		{"1", "Traducir todos los capítulos pendientes"},
		{"2", "Elegir un capítulo puntual para traducir"},
		{"3", "Descargar capítulos / imágenes desde enlace (Web)"},
		{"4", "Re-traducir todo (forzar sobreescritura)"},
		{"5", "Cambiar idioma ORIGEN (Chino ↔ Coreano ↔ Japonés)"},
		{"6", "Cambiar idioma DESTINO (Inglés ↔ Español)"},
		{"7", "Configurar motor, formato y API Key de Gemini"},
		{"8", "Ver / editar glosario de nombres"},
		{"9", "Ver auditoría de calidad QA (puntajes y correcciones)"},
		{"O", "Abrir carpeta de salida (para leer)"},
		{"0", "Salir"},
	}

	fmt.Printf("  %sUsá ↑ / ↓ + Enter  o  tocá la tecla [1-9, O, 0]:%s\n\n", cDim, cReset)
	for i, opt := range options {
		if i == selected {
			fmt.Printf("  %s%s ❯ [%s]  %-56s %s\n", cBgSel, cWhite+cBold, opt.key, opt.label, cReset)
		} else {
			fmt.Printf("     %s[%s]%s  %s\n", cCyan, opt.key, cReset, opt.label)
		}
	}
	fmt.Println()
}

func runBatchScreen(paths config.Paths, cfg config.Config, fontBytes []byte, chapter string, force bool) {
	clearScreen()
	title := "Traduciendo capítulos pendientes"
	if chapter != "" {
		title = "Traduciendo capítulo: " + chapter
	} else if force {
		title = "Re-traduciendo TODOS los capítulos"
	}

	fmt.Printf("%s╭────────────────────────────────────────────────────────────────╮%s\n", cCyan, cReset)
	fmt.Printf("%s│%s  %s%-60s%s  %s│%s\n", cCyan, cReset, cBold, title, cReset, cCyan, cReset)
	fmt.Printf("%s╰────────────────────────────────────────────────────────────────╯%s\n", cCyan, cReset)
	fmt.Printf("  %sPresioná Ctrl+C en cualquier momento para pausar sin perder avance.%s\n\n", cDim, cReset)

	ctx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSig()

	start := time.Now()
	summary, err := pipeline.Run(ctx, paths, cfg, fontBytes, pipeline.Options{
		Chapter: chapter,
		Force:   force,
		OnEvent: func(ev pipeline.Event) {
			switch ev.Type {
			case "log":
				fmt.Printf("\r\x1b[K  %s[INFO]%s %s\n", cCyan, cReset, ev.Message)
			case "chapter-start":
				fmt.Printf("\n  %s━━ Capítulo %d/%d: %s (%d imágenes) ━━%s\n", cBold+cWhite, ev.ChapterIndex, ev.TotalChaps, ev.Chapter, ev.Total, cReset)
			case "ocr":
				fmt.Printf("\r\x1b[K  OCR (%-5s)   %s  %d/%d (%s)", config.NormalizeSourceLang(cfg.SourceLang), renderBar(ev.Current, ev.Total, 24), ev.Current, ev.Total, ev.Image)
				if ev.Current == ev.Total {
					fmt.Println()
				}
			case "translate-progress":
				fmt.Printf("\r\x1b[K  Traduciendo   %s  %d/%d globos", renderBar(ev.Current, ev.Total, 24), ev.Current, ev.Total)
				if ev.Current == ev.Total {
					fmt.Println()
				}
			case "qa-report":
				scoreColor := cGreen
				if ev.QAScore < 80 {
					scoreColor = cRed
				} else if ev.QAScore < 92 {
					scoreColor = cYellow
				}
				fmt.Printf("  %s★ Calidad QA:%s %s%d/100%s  (%d globos | %d auto-mejorados | %d alertas)\n",
					cBold, cReset, scoreColor+cBold, ev.QAScore, cReset, ev.BubblesCount, ev.QAAutoFixed, ev.QALowScoreCnt)
			case "render":
				fmt.Printf("\r\x1b[K  Maquetando    %s  %d/%d (%d globos)", renderBar(ev.Current, ev.Total, 24), ev.Current, ev.Total, ev.BubblesCount)
				if ev.Current == ev.Total {
					fmt.Println()
				}
			case "chapter-done":
				fmt.Printf("  %s✓ [%s] listo (%d imágenes guardadas en salida\\%s)%s\n", cGreen, ev.Chapter, ev.Current, ev.Chapter, cReset)
			}
		},
	})

	elapsed := time.Since(start).Round(100 * time.Millisecond)
	fmt.Println()
	if err != nil {
		fmt.Printf("  %s[ERROR] %v%s\n", cRed, err, cReset)
	} else {
		fmt.Printf("  %s✓ Finalizado en %s%s\n", cGreen+cBold, elapsed, cReset)
		fmt.Printf("    Capítulos: %d  |  Imágenes nuevas: %d  |  Saltadas: %d  |  Globos traducidos: %d\n",
			summary.ChaptersProcessed, summary.ImagesProcessed, summary.ImagesSkipped, summary.BubblesTranslated)
	}
	waitAnyKey()
}

func chooseChapterScreen(paths config.Paths, cfg config.Config, fontBytes []byte) {
	chapters := config.ListInputChapters(paths)
	if len(chapters) == 0 {
		clearScreen()
		fmt.Printf("\n  %sNo hay carpetas ni imágenes dentro de:%s\n  %s\n", cYellow, cReset, paths.InputDir)
		fmt.Println("\n  Copiá tus carpetas (ej: Cap_513\\) ahí adentro y volvé a intentar.")
		waitAnyKey()
		return
	}

	sel := 0
	for {
		clearScreen()
		fmt.Printf("%s  ELEGÍ UN CAPÍTULO (↑/↓ + Enter | Esc para volver)%s\n\n", cCyan+cBold, cReset)

		// Ventana deslizable si hay cientos de capítulos
		winSize := 16
		start := max(0, sel-winSize/2)
		end := min(len(chapters), start+winSize)
		if end-start < winSize {
			start = max(0, end-winSize)
		}

		for i := start; i < end; i++ {
			ch := chapters[i]
			done, tot := config.CountTranslatedImages(paths, []config.Chapter{ch}, cfg)
			status := fmt.Sprintf("%d/%d", done, tot)
			if i == sel {
				fmt.Printf("  %s%s ❯ %-36s  [%s] %s\n", cBgSel, cWhite+cBold, ch.Name, status, cReset)
			} else {
				fmt.Printf("     %-36s  %s[%s]%s\n", ch.Name, cDim, status, cReset)
			}
		}

		k := readKey()
		switch {
		case k.vk == 0x26: // Up
			if sel > 0 {
				sel--
			} else {
				sel = len(chapters) - 1
			}
		case k.vk == 0x28: // Down
			sel = (sel + 1) % len(chapters)
		case k.vk == 0x1B || k.char == 'q' || k.char == 'Q': // Esc
			return
		case k.vk == 0x0D: // Enter
			runBatchScreen(paths, cfg, fontBytes, chapters[sel].Name, true)
			return
		}
	}
}

func configGeminiScreen(paths config.Paths, cfg *config.Config) {
	clearScreen()
	fmt.Printf("%s  CONFIGURAR MOTOR Y API KEY DE GEMINI%s\n\n", cCyan+cBold, cReset)
	fmt.Printf("  Motor actual: %s (%s)\n", cfg.TranslationProvider, providerDisplay(*cfg))
	hasKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")) != ""
	if hasKey {
		fmt.Printf("  Clave Gemini: %sConfigurada en .env%s\n", cGreen, cReset)
	} else {
		fmt.Printf("  Clave Gemini: %sSin configurar (usa traductor gratuito)%s\n", cYellow, cReset)
	}

	fmt.Println("\n  [1] Pegar / actualizar GEMINI_API_KEY (gratis en https://aistudio.google.com/apikey)")
	fmt.Println("  [2] Usar modo Automático (Gemini si hay clave, si no Gratis)")
	fmt.Println("  [3] Forzar solo Traductor Gratuito (sin API key)")
	fmt.Println("  [4] Alternar MAYÚSCULAS estilo cómic (actual:", cfg.UppercaseText, ")")
	fmt.Println("  [5] Alternar formato de salida JPG / PNG (actual:", strings.ToUpper(cfg.OutputFormat), ")")
	fmt.Println("  [0] Volver")

	k := readKey()
	switch k.char {
	case '1':
		fmt.Println()
		key := readLinePrompt("  Pegá tu GEMINI_API_KEY (vacío para cancelar): ")
		if key != "" {
			if err := config.SaveGeminiKey(paths.EnvPath, key); err != nil {
				fmt.Printf("  %sError guardando .env: %v%s\n", cRed, err, cReset)
			} else {
				cfg.TranslationProvider = "auto"
				_ = config.SaveConfig(paths, *cfg)
				fmt.Printf("  %s✓ Clave guardada. Ahora se usará Gemini IA con contexto por capítulo.%s\n", cGreen, cReset)
			}
			waitAnyKey()
		}
	case '2':
		cfg.TranslationProvider = "auto"
		_ = config.SaveConfig(paths, *cfg)
	case '3':
		cfg.TranslationProvider = "google"
		_ = config.SaveConfig(paths, *cfg)
	case '4':
		cfg.UppercaseText = !cfg.UppercaseText
		_ = config.SaveConfig(paths, *cfg)
	case '5':
		if strings.EqualFold(cfg.OutputFormat, "jpg") {
			cfg.OutputFormat = "png"
		} else {
			cfg.OutputFormat = "jpg"
		}
		_ = config.SaveConfig(paths, *cfg)
	}
}

func glossaryScreen(paths config.Paths) {
	for {
		clearScreen()
		gl := config.LoadGlossary(paths)
		keys := make([]string, 0, len(gl))
		for k := range gl {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		fmt.Printf("%s  GLOSARIO DE NOMBRES Y TÉRMINOS (%s)%s\n\n", cCyan+cBold, paths.GlossaryPath, cReset)
		if len(keys) == 0 {
			fmt.Println("  (Glosario vacío)")
		} else {
			for _, k := range keys {
				fmt.Printf("   %s%-12s%s  →  %s\n", cYellow, k, cReset, gl[k])
			}
		}

		fmt.Println("\n  [1] Agregar o modificar término")
		fmt.Println("  [2] Eliminar un término")
		fmt.Println("  [0] Volver")

		k := readKey()
		if k.vk == 0x1B || k.char == '0' || k.char == 'q' || k.char == 'Q' {
			return
		}
		if k.char == '1' {
			fmt.Println()
			src := readLinePrompt("  Texto original (chino/coreano/japonés): ")
			if src == "" {
				continue
			}
			dst := readLinePrompt("  Traducción fija deseada: ")
			if dst == "" {
				continue
			}
			gl[src] = dst
			_ = config.SaveGlossary(paths, gl)
		} else if k.char == '2' {
			fmt.Println()
			src := readLinePrompt("  Texto original exacto a borrar: ")
			if _, ok := gl[src]; ok {
				delete(gl, src)
				_ = config.SaveGlossary(paths, gl)
			}
		}
	}
}

func qaReportScreen(paths config.Paths) {
	clearScreen()
	reports := pipeline.ListQAReports(paths.CacheDir)
	fmt.Printf("%s  AUDITORÍA DE CALIDAD DE TRADUCCIÓN (QA)%s\n\n", cCyan+cBold, cReset)
	if len(reports) == 0 {
		fmt.Println("  Todavía no hay reportes QA guardados. Traducí algún capítulo primero.")
		waitAnyKey()
		return
	}

	for _, rep := range reports {
		scCol := cGreen
		if rep.AverageScore < 80 {
			scCol = cRed
		} else if rep.AverageScore < 92 {
			scCol = cYellow
		}
		fmt.Printf("  %s%-24s%s  Puntaje: %s%3d/100%s  | Globos: %d | Auto-mejorados: %d | Alertas: %d\n",
			cBold, rep.Chapter, cReset, scCol+cBold, rep.AverageScore, cReset, rep.TotalBubbles, rep.AutoImproved, rep.LowScoreCount)
		shown := 0
		for _, it := range rep.Items {
			if len(it.Issues) > 0 || len(it.AutoFixes) > 0 {
				if shown < 4 {
					fmt.Printf("     %s• [%d/100] %s → %s%s\n", cDim, it.Score, it.Original, it.Translated, cReset)
					if len(it.AutoFixes) > 0 {
						fmt.Printf("       %sAuto-fix:%s %s\n", cGreen, cReset, strings.Join(it.AutoFixes, ", "))
					}
					for _, is := range it.Issues {
						fmt.Printf("       %sAlerta (%s):%s %s\n", cYellow, is.Code, cReset, is.Detail)
					}
				}
				shown++
			}
		}
		fmt.Println()
	}
	waitAnyKey()
}

func downloadSingleChapterFlow(ctx context.Context, paths config.Paths, cfg config.Config, fontBytes []byte, ins downloader.Inspection, strict bool, convertFmt string) {
	fmt.Println()
	prompt := fmt.Sprintf("  Nombre de carpeta en entrada\\ [Enter = %q]: ", ins.SuggestedFolder)
	folderName := readLinePrompt(prompt)
	if folderName == "" {
		folderName = ins.SuggestedFolder
	}

	opts := downloader.DefaultDownloadOptions()
	opts.StrictChapterMode = strict
	opts.ConvertFormat = downloader.NormalizeConvertFormat(convertFmt)
	opts.JPEGQuality = 95
	opts.OnProgress = func(done, total, kept, skipped int, msg string) {
		fmt.Printf("\r\x1b[K  Descargando   %s  %d/%d  (guardables: %d | filtradas: %d)  %s",
			renderBar(done, total, 22), done, total, kept, skipped, msg)
		if done == total {
			fmt.Println()
		}
	}

	fmt.Printf("\n  %sDescargando y convirtiendo a %s alta calidad en entrada\\%s... (Ctrl+C para cancelar)%s\n",
		cDim, strings.ToUpper(opts.ConvertFormat), folderName, cReset)
	res, err := downloader.DownloadInspectionImages(ctx, ins, paths.InputDir, folderName, opts)
	fmt.Println()
	if err != nil {
		fmt.Printf("  %s[ERROR] %v%s\n", cRed, err, cReset)
		waitAnyKey()
		return
	}

	fmt.Printf("  %s✓ Listo: %d imágenes guardadas en entrada\\%s%s\n", cGreen+cBold, res.Saved, res.FolderName, cReset)
	fmt.Printf("    Convertidas (ej. WebP → %s): %d  |  Descartadas: %d  |  Errores HTTP: %d\n",
		strings.ToUpper(opts.ConvertFormat), res.Converted, res.Skipped, res.Failed)
	fmt.Print("\n  ¿Querés traducir este capítulo ahora mismo? (s/N): ")
	ans := readKey()
	if ans.char == 's' || ans.char == 'S' {
		runBatchScreen(paths, cfg, fontBytes, res.FolderName, false)
	}
}

func convertLocalWebPScreen(paths config.Paths) {
	clearScreen()
	fmt.Printf("%s  CONVERSOR DE .WEBP LOCALES EN ENTRADA\\%s\n\n", cCyan+cBold, cReset)
	fmt.Printf("  Escanea todas las carpetas dentro de %s y convierte cada .webp a alta calidad.\n\n", paths.InputDir)
	fmt.Println("  [1] Convertir a JPG alta calidad (95%) y reemplazar los .webp")
	fmt.Println("  [2] Convertir a PNG sin pérdida (máxima calidad) y reemplazar los .webp")
	fmt.Println("  [3] Convertir a PNG sin pérdida CONSERVANDO también los .webp originales")
	fmt.Println("  [0] Volver")

	k := readKey()
	var fmtOut string
	deleteOrig := true
	switch k.char {
	case '1':
		fmtOut = "jpg"
	case '2':
		fmtOut = "png"
	case '3':
		fmtOut = "png"
		deleteOrig = false
	default:
		return
	}

	fmt.Printf("\n  %sConvirtiendo archivos .webp a %s alta calidad...%s\n", cCyan, strings.ToUpper(fmtOut), cReset)
	conv, skip, fail, err := downloader.ConvertLocalWebPInDir(paths.InputDir, fmtOut, 95, deleteOrig)
	if err != nil {
		fmt.Printf("  %s[ERROR] %v%s\n", cRed, err, cReset)
	} else if conv == 0 && skip == 0 && fail == 0 {
		fmt.Printf("  %sNo se encontraron archivos .webp dentro de entrada\\.%s\n", cYellow, cReset)
	} else {
		fmt.Printf("  %s✓ Conversión lista: %d convertidas a %s | %d omitidas | %d errores%s\n",
			cGreen+cBold, conv, strings.ToUpper(fmtOut), skip, fail, cReset)
	}
	waitAnyKey()
}

func downloadIndexBatchFlow(ctx context.Context, paths config.Paths, cfg config.Config, fontBytes []byte, ins downloader.Inspection, convertFmt string) {
	fmt.Println()
	spec := readLinePrompt(fmt.Sprintf("  Capítulos a descargar (ej: 1-5, 3, 1,4,8 o \"todo\"; total %d; vacío = cancelar): ", len(ins.Chapters)))
	if spec == "" {
		return
	}
	indices, err := downloader.ParseRangeSelection(spec, len(ins.Chapters))
	if err != nil {
		fmt.Printf("  %s[ERROR] %v%s\n", cRed, err, cReset)
		waitAnyKey()
		return
	}

	prefix := readLinePrompt(fmt.Sprintf("  Prefijo de carpeta [Enter = %q]: ", ins.SuggestedFolder))
	if prefix == "" {
		prefix = ins.SuggestedFolder
	}
	prefix = downloader.SanitizeFolderName(prefix, "Serie")

	fmt.Printf("\n  %sDescargando %d capítulo(s) en entrada\\... (Ctrl+C para pausar)%s\n\n", cCyan, len(indices), cReset)

	totalSaved := 0
	totalChOk := 0
	for pos, idx := range indices {
		if ctx.Err() != nil {
			fmt.Printf("\n  %sDescarga pausada por el usuario.%s\n", cYellow, cReset)
			break
		}
		ch := ins.Chapters[idx]
		fmt.Printf("  %s━━ [%d/%d] %s ━━%s\n", cBold+cWhite, pos+1, len(indices), ch.Title, cReset)

		chIns, err := downloader.InspectURLSmart(ctx, ch.URL, "auto", func(msg string) {
			fmt.Printf("    %s• %s%s\n", cDim, msg, cReset)
		})
		if err != nil {
			fmt.Printf("  %s[AVISO] No se pudo abrir %s: %v%s\n", cYellow, ch.URL, err, cReset)
			continue
		}
		if chIns.BlockedReason != "" {
			fmt.Printf("  %s[BLOQUEADO] %s%s\n", cRed, chIns.BlockedReason, cReset)
			continue
		}

		var folderName string
		if ch.HasNum && ch.Number == float64(int(ch.Number)) {
			folderName = fmt.Sprintf("%s_Cap_%03d", prefix, int(ch.Number))
		} else if ch.HasNum {
			folderName = fmt.Sprintf("%s_Cap_%.1f", prefix, ch.Number)
		} else {
			folderName = fmt.Sprintf("%s_%03d", prefix, idx+1)
		}

		opts := downloader.DefaultDownloadOptions()
		opts.StrictChapterMode = true
		opts.ConvertFormat = downloader.NormalizeConvertFormat(convertFmt)
		opts.JPEGQuality = 95
		opts.OnProgress = func(done, total, kept, skipped int, msg string) {
			fmt.Printf("\r\x1b[K    Imágenes    %s  %d/%d (ok: %d | filt: %d)", renderBar(done, total, 20), done, total, kept, skipped)
			if done == total {
				fmt.Println()
			}
		}

		res, err := downloader.DownloadInspectionImages(ctx, chIns, paths.InputDir, folderName, opts)
		if err != nil {
			fmt.Printf("  %s[AVISO] %v%s\n", cYellow, err, cReset)
			continue
		}
		fmt.Printf("  %s✓ %d imágenes (%s) → entrada\\%s (conv: %d)%s\n", cGreen, res.Saved, strings.ToUpper(opts.ConvertFormat), res.FolderName, res.Converted, cReset)
		totalSaved += res.Saved
		totalChOk++

		if pos+1 < len(indices) {
			select {
			case <-ctx.Done():
			case <-time.After(350 * time.Millisecond):
			}
		}
	}

	fmt.Printf("\n  %s✓ Descarga finalizada: %d capítulos | %d imágenes en entrada\\%s\n", cGreen+cBold, totalChOk, totalSaved, cReset)
	if totalSaved > 0 {
		fmt.Print("\n  ¿Querés traducir todos los capítulos pendientes ahora mismo? (s/N): ")
		ans := readKey()
		if ans.char == 's' || ans.char == 'S' {
			runBatchScreen(paths, cfg, fontBytes, "", false)
			return
		}
	}
	waitAnyKey()
}

func downloadScreen(paths config.Paths, cfg config.Config, fontBytes []byte) {
	clearScreen()
	fmt.Printf("%s╭──────────────────────────────────────────────────────────────────╮%s\n", cCyan, cReset)
	fmt.Printf("%s│%s  %s%sDESCARGADOR INTELIGENTE DE IMÁGENES Y CAPÍTULOS%s                 %s│%s\n", cCyan, cReset, cBold, cWhite, cReset, cCyan, cReset)
	fmt.Printf("%s│%s  %sDiscrimina automáticamente: Capítulo · Índice · Página común%s    %s│%s\n", cCyan, cReset, cDim, cReset, cCyan, cReset)
	fmt.Printf("%s╰──────────────────────────────────────────────────────────────────╯%s\n\n", cCyan, cReset)

	fmt.Printf("  %sTip: escribí \"webp\" para convertir archivos .webp ya guardados en entrada\\ a JPG/PNG alta calidad.%s\n\n", cDim, cReset)
	rawURL := readLinePrompt("  Pegá el enlace (URL) a analizar o \"webp\" (vacío para volver): ")
	if rawURL == "" {
		return
	}
	if strings.EqualFold(strings.TrimSpace(rawURL), "webp") {
		convertLocalWebPScreen(paths)
		return
	}

	ctx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSig()

	fmt.Printf("\n  %sAnalizando enlace y clasificando contenido...%s\n", cCyan, cReset)
	ins, err := downloader.InspectURLSmart(ctx, rawURL, "auto", func(msg string) {
		fmt.Printf("  %s• %s%s\n", cDim, msg, cReset)
	})
	if err != nil {
		fmt.Printf("\n  %s[ERROR] %v%s\n", cRed, err, cReset)
		waitAnyKey()
		return
	}

	kindColor := cYellow
	switch ins.Kind {
	case downloader.KindChapter:
		kindColor = cGreen
	case downloader.KindIndex:
		kindColor = cCyan
	case downloader.KindOther:
		kindColor = cRed
	}

	renderMode := "HTML estático"
	if ins.UsedJS {
		renderMode = "Renderizado JS (Edge/Chrome local)"
	}

	fmt.Println()
	fmt.Printf("  %sTítulo:%s         %s\n", cBold, cReset, ins.Title)
	fmt.Printf("  %sModo lectura:%s   %s\n", cBold, cReset, renderMode)
	fmt.Printf("  %sClasificación:%s  %s%s%s\n", cBold, cReset, kindColor+cBold, downloader.KindDisplay(ins.Kind), cReset)
	fmt.Printf("  %sAnálisis:%s       %s\n", cBold, cReset, ins.KindReason)
	fmt.Printf("  %sDetectado:%s      %d imágenes candidatas (%d íconos/banners descartados) | %d enlaces de capítulos\n",
		cBold, cReset, len(ins.Images), ins.RejectedImgCount, len(ins.Chapters))

	if ins.BlockedReason != "" {
		fmt.Printf("\n  %s[BLOQUEADO] %s%s\n", cRed, ins.BlockedReason, cReset)
		waitAnyKey()
		return
	}

	if len(ins.Chapters) > 0 && (ins.Kind == downloader.KindIndex || ins.Kind == downloader.KindMixed) {
		fmt.Printf("\n  %sCapítulos encontrados (%d):%s\n", cCyan+cBold, len(ins.Chapters), cReset)
		n := len(ins.Chapters)
		for i, ch := range ins.Chapters {
			if n <= 14 || i < 10 || i >= n-3 {
				fmt.Printf("    %s[%2d]%s  %s\n", cCyan, i+1, cReset, ch.Title)
			} else if i == 10 {
				fmt.Printf("    %s ...  (%d capítulos más en el medio)%s\n", cDim, n-13, cReset)
			}
		}
		fmt.Println("\n  [1] Elegir rango de capítulos → guardar como JPG alta calidad (95%)")
		fmt.Println("  [2] Elegir rango de capítulos → guardar como PNG sin pérdida (máxima calidad)")
		if len(ins.Images) > 0 {
			fmt.Println("  [3] Descargar solo las imágenes de ESTA página (JPG alta calidad)")
		}
		fmt.Println("  [0] Volver")

		k := readKey()
		switch k.char {
		case '1':
			downloadIndexBatchFlow(ctx, paths, cfg, fontBytes, ins, "jpg")
		case '2':
			downloadIndexBatchFlow(ctx, paths, cfg, fontBytes, ins, "png")
		case '3':
			if len(ins.Images) > 0 {
				downloadSingleChapterFlow(ctx, paths, cfg, fontBytes, ins, true, "jpg")
			}
		}
		return
	}

	if len(ins.Images) == 0 {
		fmt.Printf("\n  %sNo hay imágenes descargables en este enlace.%s\n", cYellow, cReset)
		fmt.Printf("  %sTip: si la página carga imágenes por JavaScript dinámico, guardalas en entrada\\ y usá \"webp\" para convertirlas a JPG/PNG.%s\n", cDim, cReset)
		waitAnyKey()
		return
	}

	fmt.Printf("\n  [1] Descargar en entrada\\%s\\ → JPG alta calidad (95%%, filtro capítulo)\n", ins.SuggestedFolder)
	fmt.Printf("  [2] Descargar en entrada\\%s\\ → PNG sin pérdida (máxima calidad, filtro capítulo)\n", ins.SuggestedFolder)
	fmt.Println("  [3] Modo permisivo → todas las imágenes medianas/grandes en PNG sin pérdida")
	fmt.Println("  [0] Volver")

	k := readKey()
	switch k.char {
	case '1':
		downloadSingleChapterFlow(ctx, paths, cfg, fontBytes, ins, true, "jpg")
	case '2':
		downloadSingleChapterFlow(ctx, paths, cfg, fontBytes, ins, true, "png")
	case '3':
		downloadSingleChapterFlow(ctx, paths, cfg, fontBytes, ins, false, "png")
	}
}

func RunMenu(paths config.Paths, cfg config.Config, fontBytes []byte) {
	enableWindowsANSI()
	selected := 0
	const totalOpts = 11

	for {
		drawMainMenu(paths, cfg, selected)
		k := readKey()

		action := -1
		switch {
		case k.vk == 0x26: // Flecha Arriba
			selected = (selected - 1 + totalOpts) % totalOpts
		case k.vk == 0x28: // Flecha Abajo
			selected = (selected + 1) % totalOpts
		case k.vk == 0x0D: // Enter
			action = selected
		case k.vk == 0x1B || k.char == 'q' || k.char == 'Q':
			clearScreen()
			return
		case k.char >= '1' && k.char <= '9':
			action = int(k.char - '1')
			selected = action
		case k.char == 'o' || k.char == 'O':
			action = 9
			selected = 9
		case k.char == '0':
			action = 10
			selected = 10
		}

		switch action {
		case 0:
			runBatchScreen(paths, cfg, fontBytes, "", false)
		case 1:
			chooseChapterScreen(paths, cfg, fontBytes)
		case 2:
			downloadScreen(paths, cfg, fontBytes)
		case 3:
			fmt.Print("\n  ¿Seguro que querés re-traducir TODO desde cero? (s/N): ")
			ans := readKey()
			if ans.char == 's' || ans.char == 'S' {
				runBatchScreen(paths, cfg, fontBytes, "", true)
			}
		case 4:
			cfg.SourceLang = config.NextSourceLang(cfg.SourceLang)
			_ = config.SaveConfig(paths, cfg)
		case 5:
			if strings.EqualFold(cfg.TargetLang, "en") {
				cfg.TargetLang = "es"
			} else {
				cfg.TargetLang = "en"
			}
			_ = config.SaveConfig(paths, cfg)
		case 6:
			configGeminiScreen(paths, &cfg)
		case 7:
			glossaryScreen(paths)
		case 8:
			qaReportScreen(paths)
		case 9:
			_ = exec.Command("explorer.exe", paths.OutputDir).Start()
		case 10:
			clearScreen()
			return
		}
	}
}
