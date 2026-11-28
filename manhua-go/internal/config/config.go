package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type Config struct {
	TargetLang          string  `json:"target_lang"`
	SourceLang          string  `json:"source_lang"`
	TranslationProvider string  `json:"translation_provider"` // auto | gemini | google
	GeminiModel         string  `json:"gemini_model"`
	MinConfidence       float64 `json:"min_confidence"`
	OutputFormat        string  `json:"output_format"` // jpg | png
	OutputQuality       int     `json:"output_quality"`
	UppercaseText       bool    `json:"uppercase_text"`
	TileHeight          int     `json:"tile_height"`
	TileOverlap         int     `json:"tile_overlap"`
}

type Chapter struct {
	Name   string
	Dir    string
	Images []string
}

type Paths struct {
	Root         string
	InputDir     string
	OutputDir    string
	CacheDir     string
	OcrDir       string
	ConfigPath   string
	GlossaryPath string
	EnvPath      string
}

var ImageExtensions = map[string]bool{
	".jpg":  true,
	".jpeg": true,
	".png":  true,
	".webp": true,
	".bmp":  true,
}

func DefaultConfig() Config {
	return Config{
		TargetLang:          "en",
		SourceLang:          "zh-CN",
		TranslationProvider: "auto",
		GeminiModel:         "gemini-2.5-flash",
		MinConfidence:       0.45,
		OutputFormat:        "jpg",
		OutputQuality:       92,
		UppercaseText:       true,
		TileHeight:          1400,
		TileOverlap:         220,
	}
}

func ResolvePaths() Paths {
	root, err := os.Getwd()
	if err != nil {
		root = "."
	}
	// Si se ejecutó por doble clic desde otro CWD, preferir la carpeta del ejecutable si contiene ocr/ o config.json
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		if _, err1 := os.Stat(filepath.Join(exeDir, "ocr")); err1 == nil {
			root = exeDir
		} else if _, err2 := os.Stat(filepath.Join(exeDir, "config.json")); err2 == nil {
			root = exeDir
		}
	}
	return Paths{
		Root:         root,
		InputDir:     filepath.Join(root, "entrada"),
		OutputDir:    filepath.Join(root, "salida"),
		CacheDir:     filepath.Join(root, "cache"),
		OcrDir:       filepath.Join(root, "ocr"),
		ConfigPath:   filepath.Join(root, "config.json"),
		GlossaryPath: filepath.Join(root, "glosario.json"),
		EnvPath:      filepath.Join(root, ".env"),
	}
}

func EnsureDirs(p Paths) {
	for _, d := range []string{p.InputDir, p.OutputDir, p.CacheDir} {
		_ = os.MkdirAll(d, 0o755)
	}
}

func LoadEnv(envPath string) {
	raw, err := os.ReadFile(envPath)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" && os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}

func SaveGeminiKey(envPath, key string) error {
	key = strings.TrimSpace(key)
	var lines []string
	found := false
	if raw, err := os.ReadFile(envPath); err == nil {
		for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "GEMINI_API_KEY=") {
				lines = append(lines, "GEMINI_API_KEY="+key)
				found = true
			} else if line != "" {
				lines = append(lines, line)
			}
		}
	}
	if !found {
		lines = append(lines, "GEMINI_API_KEY="+key)
	}
	_ = os.Setenv("GEMINI_API_KEY", key)
	return os.WriteFile(envPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

func LoadConfig(p Paths) Config {
	EnsureDirs(p)
	LoadEnv(p.EnvPath)
	cfg := DefaultConfig()
	if raw, err := os.ReadFile(p.ConfigPath); err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}
	if cfg.TileHeight < 600 {
		cfg.TileHeight = 1400
	}
	if cfg.TileOverlap < 80 {
		cfg.TileOverlap = 220
	}
	if cfg.OutputQuality <= 0 || cfg.OutputQuality > 100 {
		cfg.OutputQuality = 92
	}
	return cfg
}

func SaveConfig(p Paths, cfg Config) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p.ConfigPath, append(b, '\n'), 0o644)
}

func LoadGlossary(p Paths) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(p.GlossaryPath)
	if err != nil {
		return out
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		return out
	}
	for k, v := range m {
		if strings.HasPrefix(k, "_") {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

func SaveGlossary(p Paths, g map[string]string) error {
	b, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p.GlossaryPath, append(b, '\n'), 0o644)
}

func EffectiveProvider(cfg Config) string {
	hasKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")) != ""
	if cfg.TranslationProvider == "gemini" && hasKey {
		return "gemini"
	}
	if cfg.TranslationProvider == "google" {
		return "google"
	}
	if hasKey {
		return "gemini"
	}
	return "google"
}

func NormalizeSourceLang(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "ko", "kr", "kor", "korean", "coreano":
		return "ko"
	case "ja", "jp", "jpn", "japanese", "japones", "japonés":
		return "ja"
	default:
		return "zh-CN"
	}
}

func NextSourceLang(cur string) string {
	switch NormalizeSourceLang(cur) {
	case "zh-CN":
		return "ko"
	case "ko":
		return "ja"
	default:
		return "zh-CN"
	}
}

func SourceLangDisplay(code string) string {
	switch NormalizeSourceLang(code) {
	case "ko":
		return "COREANO / Manhwa (ko)"
	case "ja":
		return "JAPONÉS / Manga (ja)"
	default:
		return "CHINO / Manhua (zh-CN)"
	}
}

// NaturalLess compara cadenas ordenando números naturalmente (Cap_2 antes que Cap_10)
func NaturalLess(a, b string) bool {
	ra, rb := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	ia, ib := 0, 0
	for ia < len(ra) && ib < len(rb) {
		if unicode.IsDigit(ra[ia]) && unicode.IsDigit(rb[ib]) {
			ja, jb := ia, ib
			for ja < len(ra) && unicode.IsDigit(ra[ja]) {
				ja++
			}
			for jb < len(rb) && unicode.IsDigit(rb[jb]) {
				jb++
			}
			na, errA := strconv.Atoi(string(ra[ia:ja]))
			nb, errB := strconv.Atoi(string(rb[ib:jb]))
			if errA == nil && errB == nil && na != nb {
				return na < nb
			}
			ia, ib = ja, jb
			continue
		}
		if ra[ia] != rb[ib] {
			return ra[ia] < rb[ib]
		}
		ia++
		ib++
	}
	return len(ra) < len(rb)
}

func ListInputChapters(p Paths) []Chapter {
	EnsureDirs(p)
	entries, err := os.ReadDir(p.InputDir)
	if err != nil {
		return nil
	}

	var dirNames []string
	var rootImgs []string
	for _, e := range entries {
		if e.IsDir() {
			dirNames = append(dirNames, e.Name())
		} else {
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ImageExtensions[ext] {
				rootImgs = append(rootImgs, e.Name())
			}
		}
	}

	sort.Slice(dirNames, func(i, j int) bool { return NaturalLess(dirNames[i], dirNames[j]) })
	sort.Slice(rootImgs, func(i, j int) bool { return NaturalLess(rootImgs[i], rootImgs[j]) })

	var chapters []Chapter
	if len(rootImgs) > 0 {
		chapters = append(chapters, Chapter{
			Name:   "Capitulo_Sueltos",
			Dir:    p.InputDir,
			Images: rootImgs,
		})
	}

	for _, name := range dirNames {
		fullDir := filepath.Join(p.InputDir, name)
		files, err := os.ReadDir(fullDir)
		if err != nil {
			continue
		}
		var imgs []string
		for _, f := range files {
			if f.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(f.Name()))
			if ImageExtensions[ext] {
				imgs = append(imgs, f.Name())
			}
		}
		if len(imgs) > 0 {
			sort.Slice(imgs, func(i, j int) bool { return NaturalLess(imgs[i], imgs[j]) })
			chapters = append(chapters, Chapter{
				Name:   name,
				Dir:    fullDir,
				Images: imgs,
			})
		}
	}

	return chapters
}

func OutputFilename(inputName, outputFormat string) string {
	ext := filepath.Ext(inputName)
	base := strings.TrimSuffix(inputName, ext)
	if strings.ToLower(outputFormat) == "png" {
		return base + ".png"
	}
	return base + ".jpg"
}

func CountTranslatedImages(p Paths, chapters []Chapter, cfg Config) (doneCount int, totalCount int) {
	for _, ch := range chapters {
		totalCount += len(ch.Images)
		outDir := filepath.Join(p.OutputDir, ch.Name)
		for _, img := range ch.Images {
			outPath := filepath.Join(outDir, OutputFilename(img, cfg.OutputFormat))
			if _, err := os.Stat(outPath); err == nil {
				doneCount++
			}
		}
	}
	return
}
