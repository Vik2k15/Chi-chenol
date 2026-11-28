package translator

import (
	"context"
	"strings"
	"testing"

	"manhua-translator/internal/config"
)

func TestTranslateChapterWithQA(t *testing.T) {
	cfg := config.DefaultConfig()
	gl := map[string]string{
		"尸界":  "Zombie World",
		"梁杰":  "Liang Jie",
		"安全区": "Safe Zone",
		"丧尸":  "zombie",
	}
	inputs := []string{
		"让-人-佩-服！",
		"尸界爆发的第三天，梁杰必须到达安全区。",
		"但是……教母们…",
	}
	areas := []int{32000, 60000, 28000}

	res, report, err := TranslateChapterWithQA(context.Background(), "Test_QA", inputs, areas, cfg, gl, func(s string) {
		t.Log("[LOG]", s)
	}, nil)
	if err != nil {
		t.Fatalf("TranslateChapterWithQA err: %v", err)
	}
	t.Logf("QA promedio: %d/100 | Auto-mejorados: %d | Alertas: %d", report.AverageScore, report.AutoImproved, report.LowScoreCount)
	for i, item := range report.Items {
		t.Logf("[%d] (%d/100) %s => %s | fixes=%v issues=%v", i, item.Score, item.Original, item.Translated, item.AutoFixes, item.Issues)
	}
	if len(res) != len(inputs) {
		t.Fatalf("expected %d results, got %d", len(inputs), len(res))
	}
	if report.AverageScore < 85 {
		t.Fatalf("expected high average QA score >= 85, got %d", report.AverageScore)
	}
	if !strings.Contains(strings.ToLower(res[0]), "impressive") && !strings.Contains(strings.ToLower(res[0]), "admirable") {
		t.Logf("note: idiom translated as %q", res[0])
	}
	if strings.Contains(res[2], "...g") || strings.Contains(res[2], "...G") {
		t.Fatalf("expected space after ellipsis, got %q", res[2])
	}
}

func TestTranslateKoreanAndJapaneseWithQA(t *testing.T) {
	koCfg := config.DefaultConfig()
	koCfg.SourceLang = "ko"
	koCfg.TargetLang = "es"
	koIn := []string{"괜찮아요, 걱정 마세요!", "좋-았-어!"}
	koRes, koRep, err := TranslateChapterWithQA(context.Background(), "Test_KO", koIn, []int{40000, 30000}, koCfg, nil, nil, nil)
	if err != nil {
		t.Fatalf("KO translate err: %v", err)
	}
	t.Logf("KO QA=%d/100 res=%v", koRep.AverageScore, koRes)
	if len(koRes) != 2 || koRep.AverageScore < 85 {
		t.Fatalf("unexpected KO result: score=%d res=%v", koRep.AverageScore, koRes)
	}

	jaCfg := config.DefaultConfig()
	jaCfg.SourceLang = "ja"
	jaCfg.TargetLang = "es"
	jaIn := []string{"ありがとうございます！", "大変だ、早く逃げよう！"}
	jaRes, jaRep, err := TranslateChapterWithQA(context.Background(), "Test_JA", jaIn, []int{40000, 45000}, jaCfg, nil, nil, nil)
	if err != nil {
		t.Fatalf("JA translate err: %v", err)
	}
	t.Logf("JA QA=%d/100 res=%v", jaRep.AverageScore, jaRes)
	if len(jaRes) != 2 || jaRep.AverageScore < 85 {
		t.Fatalf("unexpected JA result: score=%d res=%v", jaRep.AverageScore, jaRes)
	}
}
