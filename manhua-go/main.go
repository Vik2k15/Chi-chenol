package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"manhua-translator/internal/config"
	"manhua-translator/internal/downloader"
	"manhua-translator/internal/pipeline"
	"manhua-translator/internal/tui"
)

//go:embed assets/ComicNeue-Bold.ttf
var embeddedComicFont []byte

func runCLIDownload(ctx context.Context, paths config.Paths, rawURL, folderName, rangeSpec, convertFmt, jsMode string, inspectOnly, allImages bool) (string, error) {
	fmt.Printf("Analizando enlace: %s\n", rawURL)
	ins, err := downloader.InspectURLSmart(ctx, rawURL, jsMode, func(msg string) {
		fmt.Printf("  [JS] %s\n", msg)
	})
	if err != nil {
		return "", err
	}
	renderMode := "HTML estático"
	if ins.UsedJS {
		renderMode = "Renderizado JS (Edge/Chrome)"
	}
	fmt.Printf("  Título:        %s\n", ins.Title)
	fmt.Printf("  Modo lectura:  %s\n", renderMode)
	fmt.Printf("  Clasificación: %s\n", downloader.KindDisplay(ins.Kind))
	fmt.Printf("  Detalle:       %s\n", ins.KindReason)
	fmt.Printf("  Candidatas:    %d imágenes (%d filtradas) | %d enlaces de capítulos\n",
		len(ins.Images), ins.RejectedImgCount, len(ins.Chapters))

	if ins.BlockedReason != "" {
		return "", fmt.Errorf("%s", ins.BlockedReason)
	}

	if inspectOnly {
		for i, ch := range ins.Chapters {
			fmt.Printf("    [%2d] %s -> %s\n", i+1, ch.Title, ch.URL)
		}
		return "", nil
	}

	// Si es índice (o mixta con --range especificado), descargar capítulos seleccionados
	if ins.Kind == downloader.KindIndex || (ins.Kind == downloader.KindMixed && rangeSpec != "") {
		if rangeSpec == "" {
			fmt.Println("\nCapítulos detectados:")
			for i, ch := range ins.Chapters {
				if i < 20 {
					fmt.Printf("  [%2d] %s\n", i+1, ch.Title)
				}
			}
			if len(ins.Chapters) > 20 {
				fmt.Printf("  ... y %d más\n", len(ins.Chapters)-20)
			}
			fmt.Println("\nPara descargar capítulos desde consola, indicá --range (ej: --range 1-3 o --range todo).")
			return "", nil
		}
		indices, err := downloader.ParseRangeSelection(rangeSpec, len(ins.Chapters))
		if err != nil {
			return "", err
		}
		prefix := downloader.SanitizeFolderName(folderName, ins.SuggestedFolder)
		totalSaved := 0
		for pos, idx := range indices {
			if ctx.Err() != nil {
				break
			}
			ch := ins.Chapters[idx]
			fmt.Printf("\n[%d/%d] Analizando %s...\n", pos+1, len(indices), ch.Title)
			chIns, err := downloader.InspectURLSmart(ctx, ch.URL, jsMode, func(msg string) {
				fmt.Printf("  [JS] %s\n", msg)
			})
			if err != nil {
				fmt.Printf("  [AVISO] Error: %v\n", err)
				continue
			}
			if chIns.BlockedReason != "" {
				fmt.Printf("  [BLOQUEADO] %s\n", chIns.BlockedReason)
				continue
			}
			var chFolder string
			if ch.HasNum && ch.Number == float64(int(ch.Number)) {
				chFolder = fmt.Sprintf("%s_Cap_%03d", prefix, int(ch.Number))
			} else if ch.HasNum {
				chFolder = fmt.Sprintf("%s_Cap_%.1f", prefix, ch.Number)
			} else {
				chFolder = fmt.Sprintf("%s_%03d", prefix, idx+1)
			}
			opts := downloader.DefaultDownloadOptions()
			opts.StrictChapterMode = !allImages
			opts.ConvertFormat = downloader.NormalizeConvertFormat(convertFmt)
			opts.JPEGQuality = 95
			res, err := downloader.DownloadInspectionImages(ctx, chIns, paths.InputDir, chFolder, opts)
			if err != nil {
				fmt.Printf("  [AVISO] %v\n", err)
				continue
			}
			fmt.Printf("  ✓ %d imágenes (%s) guardadas en entrada\\%s (convertidas: %d | filtradas: %d)\n",
				res.Saved, opts.ConvertFormat, res.FolderName, res.Converted, res.Skipped)
			totalSaved += res.Saved
			if pos+1 < len(indices) {
				time.Sleep(350 * time.Millisecond)
			}
		}
		fmt.Printf("\nDescarga por índice completa: %d imágenes guardadas en entrada\\.\n", totalSaved)
		return "", nil
	}

	opts := downloader.DefaultDownloadOptions()
	opts.StrictChapterMode = !allImages
	opts.ConvertFormat = downloader.NormalizeConvertFormat(convertFmt)
	opts.JPEGQuality = 95
	opts.OnProgress = func(done, total, kept, skipped int, msg string) {
		fmt.Printf("\r  Descargando: %d/%d (guardables: %d | filtradas: %d) %s   ", done, total, kept, skipped, msg)
		if done == total {
			fmt.Println()
		}
	}
	res, err := downloader.DownloadInspectionImages(ctx, ins, paths.InputDir, folderName, opts)
	if err != nil {
		return "", err
	}
	fmt.Printf("✓ %d imágenes (%s) guardadas en entrada\\%s (convertidas: %d | descartadas: %d | errores: %d)\n",
		res.Saved, opts.ConvertFormat, res.FolderName, res.Converted, res.Skipped, res.Failed)
	return res.FolderName, nil
}

func main() {
	autoRun := flag.Bool("auto", false, "Traducir directamente sin abrir el menú interactivo")
	chapterFlag := flag.String("chapter", "", "Traducir solo una carpeta específica dentro de entrada\\")
	fromFlag := flag.String("from", "", "Idioma origen (zh-CN, ko, ja)")
	langFlag := flag.String("lang", "", "Idioma destino (en o es)")
	forceFlag := flag.Bool("force", false, "Forzar re-traducción de imágenes ya procesadas")
	downloadFlag := flag.String("download", "", "Descargar imágenes o capítulos desde una URL en entrada\\")
	nameFlag := flag.String("name", "", "Nombre de carpeta (o prefijo) para guardar la descarga en entrada\\")
	rangeFlag := flag.String("range", "", "Rango de capítulos a descargar si la URL es un índice (ej: 1-5 o todo)")
	formatFlag := flag.String("format", "jpg", "Formato de alta calidad al descargar: jpg (95%), png (sin pérdida) o keep")
	convertWebpFlag := flag.String("convert-webp", "", "Convertir archivos .webp locales en entrada\\ a jpg o png")
	jsFlag := flag.Bool("js", false, "Forzar renderizado JavaScript con Edge/Chrome local")
	noJSFlag := flag.Bool("no-js", false, "Desactivar respaldo JS (usar solo HTML estático)")
	inspectFlag := flag.Bool("inspect", false, "Solo analizar y clasificar la URL sin descargar")
	allImgsFlag := flag.Bool("all-images", false, "Desactivar filtro estricto de capítulo y bajar todas las imágenes grandes")
	flag.Parse()

	paths := config.ResolvePaths()
	cfg := config.LoadConfig(paths)
	if *fromFlag != "" {
		cfg.SourceLang = config.NormalizeSourceLang(*fromFlag)
	}
	if *langFlag != "" {
		cfg.TargetLang = *langFlag
	}

	if *convertWebpFlag != "" {
		conv, skip, fail, err := downloader.ConvertLocalWebPInDir(paths.InputDir, *convertWebpFlag, 95, true)
		if err != nil {
			fmt.Fprintf(os.Stderr, "\n[ERROR] %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Conversión WebP -> %s lista: %d convertidas | %d omitidas | %d errores\n",
			downloader.NormalizeConvertFormat(*convertWebpFlag), conv, skip, fail)
		if !*autoRun && *downloadFlag == "" {
			return
		}
	}

	if *downloadFlag != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()

		jsMode := "auto"
		if *jsFlag {
			jsMode = "force"
		} else if *noJSFlag {
			jsMode = "off"
		}
		downloadedFolder, err := runCLIDownload(ctx, paths, *downloadFlag, *nameFlag, *rangeFlag, *formatFlag, jsMode, *inspectFlag, *allImgsFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "\n[ERROR] %v\n", err)
			os.Exit(1)
		}
		if !*autoRun {
			return
		}
		if *chapterFlag == "" && downloadedFolder != "" {
			*chapterFlag = downloadedFolder
		}
	}

	if *autoRun || *chapterFlag != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()

		t0 := time.Now()
		sum, err := pipeline.Run(ctx, paths, cfg, embeddedComicFont, pipeline.Options{
			Chapter: *chapterFlag,
			Force:   *forceFlag,
			OnEvent: func(ev pipeline.Event) {
				switch ev.Type {
				case "log":
					fmt.Println("[INFO]", ev.Message)
				case "chapter-start":
					fmt.Printf("\n=== Capítulo %d/%d: %s (%d imágenes) ===\n", ev.ChapterIndex, ev.TotalChaps, ev.Chapter, ev.Total)
				case "ocr":
					fmt.Printf("\r  OCR (%s): %d/%d (%s)   ", config.NormalizeSourceLang(cfg.SourceLang), ev.Current, ev.Total, ev.Image)
					if ev.Current == ev.Total {
						fmt.Println()
					}
				case "translate-progress":
					fmt.Printf("\r  Traduciendo: %d/%d globos   ", ev.Current, ev.Total)
					if ev.Current == ev.Total {
						fmt.Println()
					}
				case "qa-report":
					fmt.Printf("  [QA] Calidad promedio: %d/100 (%d globos | %d auto-mejorados | %d alertas)\n",
						ev.QAScore, ev.BubblesCount, ev.QAAutoFixed, ev.QALowScoreCnt)
				case "render":
					fmt.Printf("\r  Maquetando: %d/%d (%d globos)   ", ev.Current, ev.Total, ev.BubblesCount)
					if ev.Current == ev.Total {
						fmt.Println()
					}
				}
			},
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "\n[ERROR] %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("\nListo en %s -> Capítulos: %d | Imágenes nuevas: %d | Saltadas: %d | Globos: %d\n",
			time.Since(t0).Round(100*time.Millisecond), sum.ChaptersProcessed, sum.ImagesProcessed, sum.ImagesSkipped, sum.BubblesTranslated)
		return
	}

	tui.RunMenu(paths, cfg, embeddedComicFont)
}
