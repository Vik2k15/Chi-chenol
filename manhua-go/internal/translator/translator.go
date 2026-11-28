package translator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"manhua-translator/internal/config"
	"manhua-translator/internal/qa"
)

const browserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

var (
	batchPartRe = regexp.MustCompile(`\[\[\s*(\d+)\s*\]\]`)
	httpClient  = &http.Client{
		Timeout: 45 * time.Second,
		Transport: &http.Transport{
			ForceAttemptHTTP2:   false,
			MaxIdleConns:        10,
			IdleConnTimeout:     60 * time.Second,
			TLSHandshakeTimeout: 15 * time.Second,
		},
	}
)

type glToken struct {
	token string
	dst   string
}

func applyGlossary(text string, glossary map[string]string) (string, []glToken) {
	keys := make([]string, 0, len(glossary))
	for k := range glossary {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })

	out := text
	var tokens []glToken
	for _, k := range keys {
		if strings.Contains(out, k) {
			tok := fmt.Sprintf("ZXQ%dQXZ", len(tokens))
			out = strings.ReplaceAll(out, k, tok)
			tokens = append(tokens, glToken{token: tok, dst: glossary[k]})
		}
	}
	return out, tokens
}

func restoreGlossary(text string, tokens []glToken) string {
	out := text
	for _, t := range tokens {
		re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(t.token))
		out = re.ReplaceAllString(out, t.dst)
	}
	return out
}

func googleGtxRequest(ctx context.Context, text, srcLang, dstLang string) (string, error) {
	u := fmt.Sprintf(
		"https://translate.googleapis.com/translate_a/single?client=gtx&sl=%s&tl=%s&dt=t&q=%s",
		url.QueryEscape(srcLang),
		url.QueryEscape(dstLang),
		url.QueryEscape(text),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("gtx HTTP %d", resp.StatusCode)
	}
	var raw []any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return "", err
	}
	if len(raw) == 0 {
		return "", fmt.Errorf("respuesta gtx vacía")
	}
	segs, ok := raw[0].([]any)
	if !ok {
		return "", fmt.Errorf("formato gtx inesperado")
	}
	var sb strings.Builder
	for _, s := range segs {
		if arr, ok := s.([]any); ok && len(arr) > 0 {
			if part, ok := arr[0].(string); ok {
				sb.WriteString(part)
			}
		}
	}
	return sb.String(), nil
}

func googleClients5Request(ctx context.Context, text, srcLang, dstLang string) (string, error) {
	u := fmt.Sprintf(
		"https://clients5.google.com/translate_a/t?client=dict-chrome-ex&sl=%s&tl=%s&q=%s",
		url.QueryEscape(srcLang),
		url.QueryEscape(dstLang),
		url.QueryEscape(text),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("clients5 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	var arrStr []string
	if err := json.Unmarshal(body, &arrStr); err == nil && len(arrStr) > 0 {
		return strings.Join(arrStr, " "), nil
	}
	var nested [][]string
	if err := json.Unmarshal(body, &nested); err == nil && len(nested) > 0 && len(nested[0]) > 0 {
		return nested[0][0], nil
	}
	return "", fmt.Errorf("formato clients5 inesperado")
}

func myMemoryRequest(ctx context.Context, text, srcLang, dstLang string) (string, error) {
	u := fmt.Sprintf(
		"https://api.mymemory.translated.net/get?q=%s&langpair=%s|%s",
		url.QueryEscape(text),
		url.QueryEscape(srcLang),
		url.QueryEscape(dstLang),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", browserUA)
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("mymemory HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		ResponseData struct {
			TranslatedText string `json:"translatedText"`
		} `json:"responseData"`
		ResponseStatus int `json:"responseStatus"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", err
	}
	if parsed.ResponseStatus != 200 || strings.TrimSpace(parsed.ResponseData.TranslatedText) == "" {
		return "", fmt.Errorf("mymemory status %d", parsed.ResponseStatus)
	}
	return parsed.ResponseData.TranslatedText, nil
}

func freeTranslateRequest(ctx context.Context, text, srcLang, dstLang string) (string, error) {
	if res, err := googleClients5Request(ctx, text, srcLang, dstLang); err == nil && strings.TrimSpace(res) != "" {
		return res, nil
	}
	if res, err := googleGtxRequest(ctx, text, srcLang, dstLang); err == nil && strings.TrimSpace(res) != "" {
		return res, nil
	}
	time.Sleep(350 * time.Millisecond)
	return myMemoryRequest(ctx, text, srcLang, dstLang)
}

// Obtiene candidatos alternativos de motores secundarios para el algoritmo Best-of-N de QA
func fetchAlternateFreeCandidates(ctx context.Context, src, srcLang, dstLang string, glossary map[string]string) []string {
	prepped, toks := applyGlossary(qa.PreprocessSource(src), glossary)
	var cands []string
	if r1, err := googleGtxRequest(ctx, prepped, srcLang, dstLang); err == nil && strings.TrimSpace(r1) != "" {
		cands = append(cands, restoreGlossary(r1, toks))
	}
	if r2, err := myMemoryRequest(ctx, prepped, srcLang, dstLang); err == nil && strings.TrimSpace(r2) != "" {
		cands = append(cands, restoreGlossary(r2, toks))
	}
	return cands
}

func translateBatchFree(ctx context.Context, texts []string, srcLang, dstLang string, glossary map[string]string, onLog func(string), onProgress func(int, int)) ([]string, error) {
	results := make([]string, len(texts))
	const chunkSize = 10

	for i := 0; i < len(texts); i += chunkSize {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		end := min(len(texts), i+chunkSize)
		chunk := texts[i:end]

		prepped := make([]string, len(chunk))
		tokList := make([][]glToken, len(chunk))
		var sb strings.Builder
		for j, t := range chunk {
			cleanedSrc := qa.PreprocessSource(t)
			p, toks := applyGlossary(cleanedSrc, glossary)
			prepped[j] = p
			tokList[j] = toks
			if j > 0 {
				sb.WriteByte('\n')
			}
			fmt.Fprintf(&sb, "[[%d]] %s", j, p)
		}

		parsedOk := false
		if trAll, err := freeTranslateRequest(ctx, sb.String(), srcLang, dstLang); err == nil {
			matches := batchPartRe.FindAllStringSubmatchIndex(trAll, -1)
			if len(matches) == len(chunk) {
				parts := map[int]string{}
				for idx, loc := range matches {
					num, err := strconv.Atoi(trAll[loc[2]:loc[3]])
					if err != nil {
						continue
					}
					valStart := loc[1]
					valEnd := len(trAll)
					if idx+1 < len(matches) {
						valEnd = matches[idx+1][0]
					}
					parts[num] = strings.TrimSpace(trAll[valStart:valEnd])
				}
				if len(parts) == len(chunk) {
					for j := range chunk {
						results[i+j] = restoreGlossary(parts[j], tokList[j])
					}
					parsedOk = true
				}
			}
		}

		if !parsedOk {
			for j := range chunk {
				if ctx.Err() != nil {
					return results, ctx.Err()
				}
				tr, err := freeTranslateRequest(ctx, prepped[j], srcLang, dstLang)
				if err != nil {
					if onLog != nil {
						onLog(fmt.Sprintf("Aviso: error en globo #%d (%v)", i+j+1, err))
					}
					results[i+j] = ""
				} else {
					results[i+j] = restoreGlossary(tr, tokList[j])
				}
				time.Sleep(200 * time.Millisecond)
			}
		} else {
			time.Sleep(240 * time.Millisecond)
		}

		if onProgress != nil {
			onProgress(end, len(texts))
		}
	}
	return results, nil
}

func callGeminiJSON(ctx context.Context, sysPrompt, userPrompt string, cfg config.Config, expectedLen int) ([]string, error) {
	apiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	if apiKey == "" {
		return nil, fmt.Errorf("GEMINI_API_KEY no configurada")
	}
	model := cfg.GeminiModel
	if model == "" {
		model = "gemini-2.5-flash"
	}
	endpoint := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", url.PathEscape(model), url.QueryEscape(apiKey))

	payload := map[string]any{
		"system_instruction": map[string]any{
			"parts": []map[string]string{{"text": sysPrompt}},
		},
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]string{{"text": userPrompt}},
			},
		},
		"generationConfig": map[string]any{
			"temperature":      0.25,
			"responseMimeType": "application/json",
		},
	}
	bodyBytes, _ := json.Marshal(payload)

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * time.Second)
			continue
		}
		respBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("Gemini HTTP %d", resp.StatusCode)
			time.Sleep(time.Duration(attempt+1) * 2500 * time.Millisecond)
			continue
		}
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("Gemini HTTP %d: %s", resp.StatusCode, string(respBytes[:min(200, len(respBytes))]))
		}

		var apiResp struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal(respBytes, &apiResp); err == nil && len(apiResp.Candidates) > 0 && len(apiResp.Candidates[0].Content.Parts) > 0 {
			rawText := apiResp.Candidates[0].Content.Parts[0].Text
			var parsed struct {
				Translations []string `json:"translations"`
			}
			if err := json.Unmarshal([]byte(rawText), &parsed); err == nil && len(parsed.Translations) == expectedLen {
				return parsed.Translations, nil
			}
		}
		lastErr = fmt.Errorf("respuesta JSON incompleta de Gemini")
		time.Sleep(time.Second)
	}
	return nil, lastErr
}

func sourceLangProfile(code string) (langName, mediumName, scriptName string) {
	switch config.NormalizeSourceLang(code) {
	case "ko":
		return "Korean", "manhwa/webtoon", "Korean (Hangul)"
	case "ja":
		return "Japanese", "manga", "Japanese (Kanji/Kana)"
	default:
		return "Chinese", "manhua", "Chinese"
	}
}

func translateBatchGemini(ctx context.Context, texts []string, cfg config.Config, glossary map[string]string, onProgress func(int, int)) ([]string, error) {
	targetName := "English"
	if strings.EqualFold(cfg.TargetLang, "es") {
		targetName = "Spanish (neutral Latin American)"
	}
	srcName, mediumName, scriptName := sourceLangProfile(cfg.SourceLang)

	var glLines []string
	for k, v := range glossary {
		glLines = append(glLines, fmt.Sprintf(`- "%s" => "%s"`, k, v))
	}
	sort.Strings(glLines)

	sysPrompt := strings.Join([]string{
		fmt.Sprintf("You are an official professional %s localizer translating %s comic speech bubbles into natural, punchy %s.", mediumName, srcName, targetName),
		"Rules:",
		"1. Keep dialogue concise so it fits cleanly inside comic speech bubbles.",
		"2. Preserve emotional tone (fear, anger, urgency, whispers, screams, SFX).",
		"3. Use context across sequential bubbles to maintain consistent names, pronouns, honorifics, and story flow.",
		`4. Output ONLY valid JSON: {"translations": ["...", "..."]} with the EXACT same length and order as the input array.`,
		fmt.Sprintf("5. Never leave untranslated %s characters or literal awkward calques.", scriptName),
	}, "\n")
	if len(glLines) > 0 {
		sysPrompt += "\n6. Strictly follow this glossary:\n" + strings.Join(glLines, "\n")
	}

	results := make([]string, len(texts))
	const chunkSize = 50
	for i := 0; i < len(texts); i += chunkSize {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		end := min(len(texts), i+chunkSize)
		chunk := make([]string, end-i)
		for j := i; j < end; j++ {
			chunk[j-i] = qa.PreprocessSource(texts[j])
		}
		chunkJSON, _ := json.Marshal(chunk)
		userPrompt := fmt.Sprintf("Translate these %d sequential %s bubbles from %s into %s:\n%s", len(chunk), mediumName, srcName, targetName, string(chunkJSON))
		trChunk, err := callGeminiJSON(ctx, sysPrompt, userPrompt, cfg, len(chunk))
		if err != nil {
			return nil, err
		}
		copy(results[i:end], trChunk)
		if onProgress != nil {
			onProgress(end, len(texts))
		}
		if end < len(texts) {
			time.Sleep(500 * time.Millisecond)
		}
	}
	return results, nil
}

// 2ª pasada de revisión QA con Gemini solo sobre globos que sacaron puntaje < 80
func polishFlaggedWithGemini(ctx context.Context, flagged []qa.Evaluation, cfg config.Config, glossary map[string]string) ([]string, error) {
	targetName := "English"
	if strings.EqualFold(cfg.TargetLang, "es") {
		targetName = "Spanish (neutral Latin American)"
	}
	srcName, mediumName, _ := sourceLangProfile(cfg.SourceLang)
	type polishReq struct {
		Original string   `json:"original"`
		Draft    string   `json:"draft"`
		Issues   []string `json:"qa_issues"`
	}
	items := make([]polishReq, len(flagged))
	for i, ev := range flagged {
		var iss []string
		for _, is := range ev.Issues {
			iss = append(iss, is.Code+": "+is.Detail)
		}
		items[i] = polishReq{Original: ev.Original, Draft: ev.Translated, Issues: iss}
	}
	reqJSON, _ := json.Marshal(items)

	var glLines []string
	for k, v := range glossary {
		glLines = append(glLines, fmt.Sprintf(`- "%s" => "%s"`, k, v))
	}
	sort.Strings(glLines)

	sysPrompt := fmt.Sprintf(
		"You are a senior comic QA editor fixing low-scoring %s -> %s %s translations.\n"+
			"Fix EVERY qa_issue listed, keep dialogue natural and concise for speech bubbles, preserve tone, and output ONLY JSON: {\"translations\": [...]}.",
		srcName, targetName, mediumName,
	)
	if len(glLines) > 0 {
		sysPrompt += "\nGlossary:\n" + strings.Join(glLines, "\n")
	}
	userPrompt := fmt.Sprintf("Rewrite and fix these %d flagged bubbles:\n%s", len(items), string(reqJSON))
	return callGeminiJSON(ctx, sysPrompt, userPrompt, cfg, len(items))
}

// TranslateChapterWithQA traduce un capítulo entero, evalúa cada globo con los 10 algoritmos de QA
// y reintenta / pule automáticamente los globos con puntaje < 80 usando Best-of-N o 2ª pasada Gemini.
func TranslateChapterWithQA(
	ctx context.Context,
	chapterName string,
	texts []string,
	bubbleAreas []int,
	cfg config.Config,
	glossary map[string]string,
	onLog func(string),
	onProgress func(int, int),
) ([]string, qa.ChapterReport, error) {
	report := qa.ChapterReport{Chapter: chapterName, TotalBubbles: len(texts)}
	if len(texts) == 0 {
		report.AverageScore = 100
		return nil, report, nil
	}

	srcLang := config.NormalizeSourceLang(cfg.SourceLang)
	cfg.SourceLang = srcLang
	provider := config.EffectiveProvider(cfg)
	usedGemini := false
	var rawTranslations []string
	var err error

	if provider == "gemini" {
		if onLog != nil {
			onLog(fmt.Sprintf("Traduciendo %d globos (%s -> %s) con contexto (Gemini %s)...", len(texts), srcLang, cfg.TargetLang, cfg.GeminiModel))
		}
		rawTranslations, err = translateBatchGemini(ctx, texts, cfg, glossary, onProgress)
		if err == nil {
			usedGemini = true
		} else if onLog != nil {
			onLog(fmt.Sprintf("Aviso Gemini (%v) -> cambiando a traductor gratuito...", err))
		}
	} else if onLog != nil {
		onLog(fmt.Sprintf("Traduciendo %d globos (%s -> %s, traductor gratuito + glosario)...", len(texts), srcLang, cfg.TargetLang))
	}

	if !usedGemini {
		rawTranslations, err = translateBatchFree(ctx, texts, srcLang, cfg.TargetLang, glossary, onLog, onProgress)
		if err != nil && ctx.Err() != nil {
			return nil, report, err
		}
	}

	// Pasada QA: evaluar cada globo y reparar normalizaciones/calcos
	evals := make([]qa.Evaluation, len(texts))
	var retryIndices []int

	for i, orig := range texts {
		area := 0
		if i < len(bubbleAreas) {
			area = bubbleAreas[i]
		}
		rawTr := ""
		if i < len(rawTranslations) {
			rawTr = rawTranslations[i]
		}
		ev := qa.Evaluate(orig, rawTr, cfg.TargetLang, glossary, area)
		if len(ev.AutoFixes) > 0 {
			report.AutoImproved++
		}
		evals[i] = ev
		if ev.NeedsRetry {
			retryIndices = append(retryIndices, i)
		}
	}

	// Auto-corrección de globos con puntaje < 80
	if len(retryIndices) > 0 && ctx.Err() == nil {
		if onLog != nil {
			onLog(fmt.Sprintf("QA detectó %d globo(s) mejorables (<80/100) -> ejecutando 2ª pasada automática...", len(retryIndices)))
		}
		if usedGemini {
			flagged := make([]qa.Evaluation, len(retryIndices))
			for k, idx := range retryIndices {
				flagged[k] = evals[idx]
			}
			if polished, err := polishFlaggedWithGemini(ctx, flagged, cfg, glossary); err == nil {
				for k, idx := range retryIndices {
					area := 0
					if idx < len(bubbleAreas) {
						area = bubbleAreas[idx]
					}
					best := qa.PickBest(texts[idx], []string{evals[idx].Translated, polished[k]}, cfg.TargetLang, glossary, area)
					if best.Score > evals[idx].Score {
						best.AutoFixes = append(best.AutoFixes, "pulido por 2ª pasada QA Gemini")
						evals[idx] = best
						report.AutoImproved++
					}
				}
			}
		} else {
			for _, idx := range retryIndices {
				if ctx.Err() != nil {
					break
				}
				area := 0
				if idx < len(bubbleAreas) {
					area = bubbleAreas[idx]
				}
				alts := fetchAlternateFreeCandidates(ctx, texts[idx], srcLang, cfg.TargetLang, glossary)
				cands := append([]string{evals[idx].Translated}, alts...)
				best := qa.PickBest(texts[idx], cands, cfg.TargetLang, glossary, area)
				if best.Score > evals[idx].Score {
					best.AutoFixes = append(best.AutoFixes, "mejorado por selección Best-of-N")
					evals[idx] = best
					report.AutoImproved++
				}
				time.Sleep(180 * time.Millisecond)
			}
		}
	}

	// Armar resultados finales y métricas del capítulo
	finalOut := make([]string, len(texts))
	scoreSum := 0
	for i, ev := range evals {
		finalOut[i] = ev.Translated
		scoreSum += ev.Score
		if ev.Score < 80 {
			report.LowScoreCount++
		}
	}
	report.AverageScore = scoreSum / len(evals)
	report.Items = evals

	return finalOut, report, nil
}
