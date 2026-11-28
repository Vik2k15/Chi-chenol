package qa

import (
	"strings"
	"testing"
)

func TestPreprocessAndIdiomRepair(t *testing.T) {
	pre := PreprocessSource("让-人-佩-服！")
	if pre != "让人佩服！" {
		t.Fatalf("expected 让人佩服！, got %q", pre)
	}

	ev := Evaluate("让人佩服！", "Let people admire you!", "en", nil, 40000)
	if !strings.Contains(strings.ToLower(ev.Translated), "impressive") {
		t.Fatalf("expected idiom repair to 'Impressive', got %q", ev.Translated)
	}
	if ev.Score < 90 {
		t.Fatalf("expected high score after repair, got %d (%+v)", ev.Score, ev.Issues)
	}
}

func TestGlueAndResidualDetection(t *testing.T) {
	evGlue := Evaluate("但是……教母们…", "But...godmothers...", "en", nil, 30000)
	if evGlue.Translated != "But... godmothers..." {
		t.Fatalf("expected space after ellipsis, got %q", evGlue.Translated)
	}

	evBad := Evaluate("梁杰必须到达安全区。", "Liang Jie 必须到达安全区", "en", map[string]string{"安全区": "Safe Zone"}, 30000)
	if !evBad.NeedsRetry || evBad.Score >= 80 {
		t.Fatalf("expected residual CJK + missing glossary to trigger NeedsRetry, got score=%d", evBad.Score)
	}

	best := PickBest(
		"梁杰必须到达安全区。",
		[]string{"Liang Jie 必须到达安全区", "Liang Jie must reach the Safe Zone."},
		"en",
		map[string]string{"梁杰": "Liang Jie", "安全区": "Safe Zone"},
		30000,
	)
	if best.Translated != "Liang Jie must reach the Safe Zone." || best.Score < 95 {
		t.Fatalf("PickBest failed to select clean candidate: %+v", best)
	}
}

func TestKoreanAndJapaneseQA(t *testing.T) {
	if got := PreprocessSource("좋-았-어!"); got != "좋았어!" {
		t.Fatalf("expected Hangul hyphen strip, got %q", got)
	}

	// Verificar que caracteres residuales coreanos y japoneses disparen alerta + retry
	evKo := Evaluate("괜찮아요, 걱정 마세요!", "It's okay, 걱정 마세요!", "en", nil, 30000)
	if !evKo.NeedsRetry || evKo.Score >= 80 {
		t.Fatalf("expected residual Hangul to trigger NeedsRetry, got score=%d", evKo.Score)
	}
	evJa := Evaluate("ありがとうございます！", "Thank you ございます!", "en", nil, 30000)
	if !evJa.NeedsRetry || evJa.Score >= 80 {
		t.Fatalf("expected residual Kana to trigger NeedsRetry, got score=%d", evJa.Score)
	}

	// Verificar que traducciones concisas de japonés/coreano no disparen falso positivo TRUNCATED
	evJaOk := Evaluate("ありがとうございます！", "Thank you!", "en", nil, 30000)
	if evJaOk.Score < 95 {
		t.Fatalf("expected clean Japanese translation to score >=95, got %d (%+v)", evJaOk.Score, evJaOk.Issues)
	}
	evKoOk := Evaluate("죄송합니다!", "Sorry!", "en", nil, 30000)
	if evKoOk.Score < 95 {
		t.Fatalf("expected clean Korean translation to score >=95, got %d (%+v)", evKoOk.Score, evKoOk.Issues)
	}
}
