package qa

import (
	"html"
	"math"
	"regexp"
	"strings"
	"unicode"
)

// Issue representa un problema detectado por los algoritmos de QA en un globo
type Issue struct {
	Code    string `json:"code"`
	Severity string `json:"severity"` // "high" | "medium" | "low"
	Penalty int    `json:"penalty"`
	Detail  string `json:"detail"`
}

// Evaluation es el resultado completo del análisis de calidad (0-100)
type Evaluation struct {
	Original   string   `json:"original"`
	Translated string   `json:"translated"`
	Score      int      `json:"score"`
	Issues     []Issue  `json:"issues"`
	AutoFixes  []string `json:"auto_fixes,omitempty"`
	NeedsRetry bool     `json:"needs_retry"`
}

// ChapterReport resume la calidad del capítulo entero
type ChapterReport struct {
	Chapter       string       `json:"chapter"`
	AverageScore  int          `json:"average_score"`
	TotalBubbles  int          `json:"total_bubbles"`
	AutoImproved  int          `json:"auto_improved"`
	LowScoreCount int          `json:"low_score_count"`
	Items         []Evaluation `json:"items"`
}

var (
	leakedTokenRe = regexp.MustCompile(`(?i)(ZXQ\d+QXZ|\[\[\s*\d+\s*\]\])`)
	multiSpaceRe  = regexp.MustCompile(`\s+`)
	// Espaciado limpio después de puntos suspensivos/puntuación pegada a una letra (evita "BUT...GODMOTHERS")
	ellipsisGlueRe = regexp.MustCompile(`(\.{3})([A-Za-zÁÉÍÓÚÑáéíóúñ])`)
	punctGlueRe    = regexp.MustCompile(`([!?.,;:])([A-Za-zÁÉÍÓÚÑáéíóúñ])`)
	spaceBeforeRe  = regexp.MustCompile(`\s+([!?.,;:])`)
	// Guiones dramáticos CJK/Hangul entre caracteres sueltos (ej: 让-人-佩-服 -> 让人佩服, 좋-았-어 -> 좋았어)
	cjkHyphenRe = regexp.MustCompile(`([\p{Han}\p{Hangul}\p{Hiragana}\p{Katakana}])[-—–~]([\p{Han}\p{Hangul}\p{Hiragana}\p{Katakana}])`)
	// Puntos medios sueltos al final de frase que suelen venir de OCR de "……"
	trailingDotRe = regexp.MustCompile(`[·・]+$`)
)

// Calcos literales muy frecuentes de chino -> inglés/español en manhuas
type idiomRule struct {
	pattern *regexp.Regexp
	en      string
	es      string
	note    string
}

var comicIdiomRules = []idiomRule{
	{
		pattern: regexp.MustCompile(`(?i)\blet\s+people\s+admire(\s+you)?\b`),
		en:      "Impressive",
		es:      "Impresionante",
		note:    "calco chino '让人佩服' corregido",
	},
	{
		pattern: regexp.MustCompile(`(?i)\b(are\s+you\s+)?(courting|seeking|looking\s+for)\s+death\b`),
		en:      "You've got a death wish",
		es:      "¿Buscás morir?",
		note:    "modismo chino '找死' naturalizado",
	},
	{
		pattern: regexp.MustCompile(`(?i)^\s*(hateful|abominable|detestable)\s*[!.]*\s*$`),
		en:      "Damn it!",
		es:      "¡Maldición!",
		note:    "exclamación china '可恶' naturalizada",
	},
	{
		pattern: regexp.MustCompile(`(?i)^\s*save\s+life\s*[!.]*\s*$`),
		en:      "Help!",
		es:      "¡Ayuda!",
		note:    "exclamación china '救命' naturalizada",
	},
	{
		pattern: regexp.MustCompile(`(?i)^\s*not\s+good\s*[!.]*\s*$`),
		en:      "Oh no!",
		es:      "¡Oh no!",
		note:    "exclamación china '不好' naturalizada",
	},
	{
		pattern: regexp.MustCompile(`(?i)\bwhat\s+person\b`),
		en:      "who",
		es:      "quién",
		note:    "calco chino '什么人' corregido",
	},
	{
		pattern: regexp.MustCompile(`(?i)\bthere\s+is\s+no\s+way\s+out\b`),
		en:      "no way out",
		es:      "sin salida",
		note:    "frase comprimida para globo",
	},
}

// PreprocessSource limpia separadores dramáticos chinos ("让-人-佩-服！" -> "让人佩服！")
// para que el traductor reconozca el modismo en lugar de traducir carácter por carácter.
func PreprocessSource(src string) string {
	out := strings.TrimSpace(src)
	// Repetir porque la regex consume pares adyacentes
	for i := 0; i < 4; i++ {
		next := cjkHyphenRe.ReplaceAllString(out, "$1$2")
		if next == out {
			break
		}
		out = next
	}
	return out
}

func countCJK(s string) int {
	n := 0
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) ||
			(r >= 0x3400 && r <= 0x4DBF) ||
			(r >= 0x3040 && r <= 0x30FF) ||
			(r >= 0x31F0 && r <= 0x31FF) ||
			(r >= 0xAC00 && r <= 0xD7AF) ||
			(r >= 0x1100 && r <= 0x11FF) ||
			(r >= 0x3130 && r <= 0x318F) {
			n++
		}
	}
	return n
}

func hasKanaOrHangul(s string) bool {
	for _, r := range s {
		if (r >= 0x3040 && r <= 0x30FF) ||
			(r >= 0x31F0 && r <= 0x31FF) ||
			(r >= 0xAC00 && r <= 0xD7AF) ||
			(r >= 0x1100 && r <= 0x11FF) ||
			(r >= 0x3130 && r <= 0x318F) {
			return true
		}
	}
	return false
}

func countLetters(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// NormalizeAndRepair limpia entidades HTML, espaciado tras puntuación, tono (?, !, ...) y calcos literales.
func NormalizeAndRepair(src, tr, targetLang string) (string, []string) {
	var fixes []string
	out := strings.TrimSpace(tr)
	if out == "" {
		return "", fixes
	}

	// 1. Decodificar entidades HTML (&quot;, &#39;, etc.)
	unesc := html.UnescapeString(out)
	if unesc != out {
		out = unesc
		fixes = append(fixes, "entidades HTML decodificadas")
	}

	// 2. Normalizar signos CJK y comillas
	out = strings.ReplaceAll(out, "\r\n", " ")
	out = strings.ReplaceAll(out, "\n", " ")
	out = strings.ReplaceAll(out, "！", "!")
	out = strings.ReplaceAll(out, "？", "?")
	out = strings.ReplaceAll(out, "……", "...")
	out = strings.ReplaceAll(out, "…", "...")
	out = trailingDotRe.ReplaceAllString(out, "...")
	out = strings.ReplaceAll(out, "，", ", ")
	out = strings.ReplaceAll(out, "、", ", ")
	out = strings.ReplaceAll(out, "。", ".")
	out = strings.ReplaceAll(out, "’", "'")
	for _, q := range []string{"“", "”", "「", "」", "『", "』"} {
		out = strings.ReplaceAll(out, q, `"`)
	}

	// 3. Corregir palabras pegadas tras puntos suspensivos o puntuación (ej: "BUT...GODMOTHERS" -> "BUT... GODMOTHERS")
	beforeGlue := out
	out = ellipsisGlueRe.ReplaceAllString(out, "$1 $2")
	out = punctGlueRe.ReplaceAllString(out, "$1 $2")
	out = spaceBeforeRe.ReplaceAllString(out, "$1")
	out = multiSpaceRe.ReplaceAllString(out, " ")
	out = strings.TrimSpace(out)
	if out != beforeGlue {
		fixes = append(fixes, "espaciado de puntuación normalizado")
	}

	// 4. Corregir calcos literales conocidos de manhua chino
	isEs := strings.EqualFold(targetLang, "es")
	for _, rule := range comicIdiomRules {
		if rule.pattern.MatchString(out) {
			repl := rule.en
			if isEs {
				repl = rule.es
			}
			out = rule.pattern.ReplaceAllString(out, repl)
			fixes = append(fixes, rule.note)
		}
	}

	// 5. Eliminar bucles obvios de palabra repetida 4+ veces seguidas (error clásico de MTL)
	words := strings.Fields(out)
	if len(words) >= 4 {
		var dedup []string
		runCount := 1
		removedLoop := false
		for i, w := range words {
			if i > 0 && strings.EqualFold(strings.Trim(w, ".,!?"), strings.Trim(words[i-1], ".,!?")) {
				runCount++
				if runCount <= 2 {
					dedup = append(dedup, w)
				} else {
					removedLoop = true
				}
			} else {
				runCount = 1
				dedup = append(dedup, w)
			}
		}
		if removedLoop {
			out = strings.Join(dedup, " ")
			fixes = append(fixes, "bucle de palabras repetidas recortado")
		}
	}

	// 6. Preservar tono final (pregunta ? / exclamación ! / puntos suspensivos ...) si el chino lo tenía y se perdió
	srcTrim := strings.TrimSpace(src)
	if (strings.HasSuffix(srcTrim, "？") || strings.HasSuffix(srcTrim, "?")) && !strings.Contains(out, "?") {
		out = strings.TrimRight(out, ".") + "?"
		fixes = append(fixes, "signo de pregunta restaurado")
	} else if (strings.HasSuffix(srcTrim, "！") || strings.HasSuffix(srcTrim, "!")) && !strings.ContainsAny(out, "!?") {
		out = strings.TrimRight(out, ".") + "!"
		fixes = append(fixes, "tono exclamativo restaurado")
	} else if (strings.HasSuffix(srcTrim, "……") || strings.HasSuffix(srcTrim, "…")) && !strings.HasSuffix(out, "...") && !strings.HasSuffix(out, "!") && !strings.HasSuffix(out, "?") {
		out = strings.TrimRight(out, ".") + "..."
		fixes = append(fixes, "puntos suspensivos restaurados")
	}

	return strings.TrimSpace(out), fixes
}

// detectNgramLoop detecta repeticiones anómalas de bigramas/trigramas típicas de fallos de traducción
func detectNgramLoop(text string) bool {
	words := strings.Fields(strings.ToLower(text))
	if len(words) < 6 {
		return false
	}
	bigrams := map[string]int{}
	for i := 0; i < len(words)-1; i++ {
		bg := words[i] + " " + words[i+1]
		bigrams[bg]++
		if bigrams[bg] >= 3 {
			return true
		}
	}
	return false
}

// Evaluate audita una traducción individual y devuelve un puntaje de 0 a 100 + lista de problemas.
func Evaluate(src, tr, targetLang string, glossary map[string]string, bubbleAreaPx int) Evaluation {
	repaired, fixes := NormalizeAndRepair(src, tr, targetLang)
	ev := Evaluation{
		Original:   src,
		Translated: repaired,
		Score:      100,
		AutoFixes:  fixes,
	}

	addIssue := func(code, severity string, penalty int, detail string) {
		ev.Issues = append(ev.Issues, Issue{
			Code:     code,
			Severity: severity,
			Penalty:  penalty,
			Detail:   detail,
		})
		ev.Score -= penalty
	}

	// 1. Traducción vacía
	if strings.TrimSpace(repaired) == "" {
		addIssue("EMPTY", "high", 100, "traducción vacía")
		ev.Score = 0
		ev.NeedsRetry = true
		return ev
	}

	// 2. Caracteres originales sin traducir (Chino / Japonés / Coreano residual)
	if remCJK := countCJK(repaired); remCJK > 0 {
		pen := min(70, 35+remCJK*10)
		addIssue("RESIDUAL_SCRIPT", "high", pen, "quedaron caracteres originales (chino/japonés/coreano) sin traducir")
	}

	// 3. Tokens internos filtrados (glosario o separador de lote)
	if leakedTokenRe.MatchString(repaired) {
		addIssue("LEAKED_TOKEN", "high", 55, "se filtró un marcador interno de glosario o lote")
	}

	// 4. Caracteres corruptos / mojibake
	if strings.ContainsRune(repaired, '\uFFFD') {
		addIssue("MOJIBAKE", "high", 45, "caracteres de reemplazo corruptos")
	}

	// 5. Verificación de proporción de longitud (Chino/Coreano/Japonés -> EN/ES)
	srcCJK := countCJK(src)
	trLen := len([]rune(repaired))
	minSrcChars := 4
	minRatio := 1.1
	if hasKanaOrHangul(src) {
		// Japonés (kana) y coreano (hangul) son fonéticos y usan más caracteres por palabra que el chino
		minSrcChars = 6
		minRatio = 0.55
	}
	if srcCJK >= minSrcChars {
		ratio := float64(trLen) / float64(srcCJK)
		if ratio < minRatio {
			addIssue("TRUNCATED", "high", 35, "traducción demasiado corta respecto al original")
		} else if ratio > 11.5 && trLen > 95 {
			addIssue("BLOATED", "medium", 22, "traducción excesivamente inflada o repetitiva")
		}
	}

	// 6. Sin letras cuando el origen sí tenía texto CJK
	if srcCJK >= 2 && countLetters(repaired) == 0 {
		addIssue("NO_LETTERS", "high", 50, "sin palabras reconocibles en la salida")
	}

	// 7. Detección de bucle de n-gramas repetidos
	if detectNgramLoop(repaired) {
		addIssue("REPETITION_LOOP", "high", 40, "repetición anómala de frases (bucle MTL)")
	}

	// 8. Cumplimiento estricto del glosario
	lowTr := strings.ToLower(repaired)
	for k, v := range glossary {
		if strings.Contains(src, k) {
			if !strings.Contains(lowTr, strings.ToLower(v)) {
				addIssue("GLOSSARY_MISS", "medium", 18, "faltó término del glosario: "+k+" -> "+v)
			}
		}
	}

	// 9. Ajuste visual al área del globo (evita desbordes o letra diminuta ilegible)
	if bubbleAreaPx > 0 && trLen > 0 {
		pxPerChar := float64(bubbleAreaPx) / float64(trLen)
		if pxPerChar < 110 && trLen > 35 {
			addIssue("OVERCROWDED_BUBBLE", "low", 10, "texto algo extenso para el tamaño del globo")
		}
	}

	// 10. Detección de patrones aún muy literales/artificiales
	if math.Abs(float64(len(strings.Split(repaired, "-")))) >= 4 && len(strings.Fields(repaired)) <= 3 {
		addIssue("CHOPPY_HYPHENS", "low", 12, "demasiados guiones literales en la traducción")
	}

	if ev.Score < 0 {
		ev.Score = 0
	}
	// Disparar reintento automático / 2ª pasada si el puntaje es menor a 80
	ev.NeedsRetry = ev.Score < 80
	return ev
}

// PickBest elige el candidato de traducción con mayor puntaje de QA (desempata por menor cantidad de alertas).
func PickBest(src string, candidates []string, targetLang string, glossary map[string]string, bubbleAreaPx int) Evaluation {
	var best Evaluation
	initialized := false
	for _, cand := range candidates {
		ev := Evaluate(src, cand, targetLang, glossary, bubbleAreaPx)
		if !initialized || ev.Score > best.Score || (ev.Score == best.Score && len(ev.Issues) < len(best.Issues)) {
			best = ev
			initialized = true
		}
	}
	return best
}
