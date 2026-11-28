package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"manhua-translator/internal/cleaner"
	"manhua-translator/internal/config"
	"manhua-translator/internal/grouper"
	"manhua-translator/internal/ocr"
	"manhua-translator/internal/qa"
	"manhua-translator/internal/translator"
)

type Event struct {
	Type          string
	Chapter       string
	ChapterIndex  int
	TotalChaps    int
	Image         string
	Current       int
	Total         int
	BubblesCount  int
	QAScore       int
	QAAutoFixed   int
	QALowScoreCnt int
	Message       string
}

type Options struct {
	Chapter string
	Force   bool
	OnEvent func(Event)
}

type Summary struct {
	ChaptersProcessed int
	ImagesProcessed   int
	ImagesSkipped     int
	BubblesTranslated int
	AvgQAScore        int
	TotalQAAutoFixed  int
	TotalQAAlerts     int
}

type chapterCache struct {
	Translations map[string]string `json:"translations"`
}

var safeFileRe = regexp.MustCompile(`[^a-zA-Z0-9._-]`)

func loadCache(cacheDir, chapterName string) (string, chapterCache) {
	safe := safeFileRe.ReplaceAllString(chapterName, "_")
	p := filepath.Join(cacheDir, safe+".json")
	c := chapterCache{Translations: map[string]string{}}
	if raw, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(raw, &c)
		if c.Translations == nil {
			c.Translations = map[string]string{}
		}
	}
	return p, c
}

func saveCache(p string, c chapterCache) {
	if b, err := json.MarshalIndent(c, "", "  "); err == nil {
		_ = os.WriteFile(p, b, 0o644)
	}
}

func SaveQAReport(cacheDir string, report qa.ChapterReport) {
	safe := safeFileRe.ReplaceAllString(report.Chapter, "_")
	p := filepath.Join(cacheDir, safe+"_qa.json")
	if b, err := json.MarshalIndent(report, "", "  "); err == nil {
		_ = os.WriteFile(p, b, 0o644)
	}
}

func ListQAReports(cacheDir string) []qa.ChapterReport {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return nil
	}
	var reports []qa.ChapterReport
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), "_qa.json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(cacheDir, e.Name()))
		if err != nil {
			continue
		}
		var rep qa.ChapterReport
		if err := json.Unmarshal(raw, &rep); err == nil && rep.Chapter != "" {
			reports = append(reports, rep)
		}
	}
	sort.Slice(reports, func(i, j int) bool {
		return config.NaturalLess(reports[i].Chapter, reports[j].Chapter)
	})
	return reports
}

type pendingImg struct {
	name    string
	inPath  string
	outPath string
}

type pageJob struct {
	item    pendingImg
	rgba    *image.RGBA
	bubbles []grouper.Bubble
}

type trSlot struct {
	pageIdx   int
	bubbleIdx int
	cacheKey  string
}

func Run(ctx context.Context, paths config.Paths, cfg config.Config, fontBytes []byte, opts Options) (Summary, error) {
	var sum Summary
	emit := func(ev Event) {
		if opts.OnEvent != nil {
			opts.OnEvent(ev)
		}
	}
	logMsg := func(msg string) {
		emit(Event{Type: "log", Message: msg})
	}

	chapters := config.ListInputChapters(paths)
	if opts.Chapter != "" {
		var filtered []config.Chapter
		for _, c := range chapters {
			if strings.EqualFold(c.Name, opts.Chapter) {
				filtered = append(filtered, c)
			}
		}
		chapters = filtered
	}

	if len(chapters) == 0 {
		logMsg("No se encontraron imágenes ni capítulos en entrada\\.")
		return sum, nil
	}

	glossary := config.LoadGlossary(paths)
	srcLang := config.NormalizeSourceLang(cfg.SourceLang)
	cfg.SourceLang = srcLang
	provider := config.EffectiveProvider(cfg)

	renderer, err := cleaner.NewRenderer(fontBytes)
	if err != nil {
		return sum, err
	}
	defer renderer.Close()

	ocrEngine := ocr.NewEngine(paths.OcrDir, cfg)
	ocrStarted := false
	defer ocrEngine.Close()

	qaScoreTotal := 0
	qaChapterCount := 0

	for chIdx, ch := range chapters {
		if ctx.Err() != nil {
			logMsg("Proceso pausado por el usuario.")
			break
		}

		outDir := filepath.Join(paths.OutputDir, ch.Name)
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return sum, err
		}

		emit(Event{
			Type:         "chapter-start",
			Chapter:      ch.Name,
			ChapterIndex: chIdx + 1,
			TotalChaps:   len(chapters),
			Total:        len(ch.Images),
		})

		var pending []pendingImg
		for _, imgName := range ch.Images {
			outPath := filepath.Join(outDir, config.OutputFilename(imgName, cfg.OutputFormat))
			if !opts.Force {
				if _, err := os.Stat(outPath); err == nil {
					sum.ImagesSkipped++
					continue
				}
			}
			pending = append(pending, pendingImg{
				name:    imgName,
				inPath:  filepath.Join(ch.Dir, imgName),
				outPath: outPath,
			})
		}

		if len(pending) == 0 {
			logMsg(fmt.Sprintf("[%s] Ya traducido (%d págs), saltando.", ch.Name, len(ch.Images)))
			sum.ChaptersProcessed++
			continue
		}

		if !ocrStarted {
			if err := ocrEngine.Start(logMsg); err != nil {
				return sum, err
			}
			ocrStarted = true
		}

		cachePath, cache := loadCache(paths.CacheDir, ch.Name)
		var work []pageJob
		var textsToTranslate []string
		var bubbleAreas []int
		var slots []trSlot

		// Fase 1: OCR + Agrupación de globos
		for i, item := range pending {
			if ctx.Err() != nil {
				break
			}
			emit(Event{
				Type:    "ocr",
				Chapter: ch.Name,
				Image:   item.name,
				Current: i + 1,
				Total:   len(pending),
			})

			dets, rgba, _, err := ocrEngine.RecognizeImage(item.inPath)
			if err != nil {
				logMsg(fmt.Sprintf("[%s/%s] Error OCR: %v", ch.Name, item.name, err))
				continue
			}

			bubbles := grouper.GroupDetections(dets, rgba, cfg.MinConfidence, srcLang)
			pIdx := len(work)
			work = append(work, pageJob{item: item, rgba: rgba, bubbles: bubbles})

			for bIdx := range bubbles {
				orig := bubbles[bIdx].OriginalText
				ck := fmt.Sprintf("%s->%s::%s::%s", srcLang, cfg.TargetLang, provider, orig)
				if !opts.Force {
					if cached, ok := cache.Translations[ck]; ok && cached != "" {
						work[pIdx].bubbles[bIdx].TranslatedText = cached
						continue
					}
				}
				textsToTranslate = append(textsToTranslate, orig)
				bubbleAreas = append(bubbleAreas, bubbles[bIdx].RenderBox.Width*bubbles[bIdx].RenderBox.Height)
				slots = append(slots, trSlot{pageIdx: pIdx, bubbleIdx: bIdx, cacheKey: ck})
			}
		}

		if ctx.Err() != nil {
			break
		}

		// Fase 2: Traducción contextual + Auditoría y Auto-Reparación QA
		var chReport qa.ChapterReport
		if len(textsToTranslate) > 0 {
			emit(Event{
				Type:         "translate-start",
				Chapter:      ch.Name,
				BubblesCount: len(textsToTranslate),
			})

			trList, rep, err := translator.TranslateChapterWithQA(ctx, ch.Name, textsToTranslate, bubbleAreas, cfg, glossary, logMsg, func(done, total int) {
				emit(Event{
					Type:    "translate-progress",
					Chapter: ch.Name,
					Current: done,
					Total:   total,
				})
			})
			if err != nil && ctx.Err() != nil {
				break
			}
			chReport = rep

			for k, sl := range slots {
				val := ""
				if k < len(trList) && strings.TrimSpace(trList[k]) != "" {
					val = trList[k]
				}
				if val != "" {
					work[sl.pageIdx].bubbles[sl.bubbleIdx].TranslatedText = val
					cache.Translations[sl.cacheKey] = val
					sum.BubblesTranslated++
				}
			}
			saveCache(cachePath, cache)
			SaveQAReport(paths.CacheDir, chReport)
			qaScoreTotal += chReport.AverageScore
			qaChapterCount++
			sum.TotalQAAutoFixed += chReport.AutoImproved
			sum.TotalQAAlerts += chReport.LowScoreCount

			emit(Event{
				Type:          "qa-report",
				Chapter:       ch.Name,
				BubblesCount:  chReport.TotalBubbles,
				QAScore:       chReport.AverageScore,
				QAAutoFixed:   chReport.AutoImproved,
				QALowScoreCnt: chReport.LowScoreCount,
			})
		}

		// Fase 3: Limpieza y maquetación TrueType
		for i, job := range work {
			if ctx.Err() != nil {
				break
			}
			emit(Event{
				Type:         "render",
				Chapter:      ch.Name,
				Image:        job.item.name,
				Current:      i + 1,
				Total:        len(work),
				BubblesCount: len(job.bubbles),
			})
			if err := renderer.RenderAndSave(job.rgba, job.bubbles, job.item.outPath, cfg); err != nil {
				logMsg(fmt.Sprintf("[%s/%s] Error render: %v", ch.Name, job.item.name, err))
				continue
			}
			sum.ImagesProcessed++
		}

		sum.ChaptersProcessed++
		emit(Event{
			Type:          "chapter-done",
			Chapter:       ch.Name,
			Current:       len(work),
			QAScore:       chReport.AverageScore,
			QAAutoFixed:   chReport.AutoImproved,
			QALowScoreCnt: chReport.LowScoreCount,
		})
	}

	if qaChapterCount > 0 {
		sum.AvgQAScore = qaScoreTotal / qaChapterCount
	}
	return sum, nil
}
