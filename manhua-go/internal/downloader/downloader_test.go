package downloader

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInspectHTMLDiscriminatesIndexVsChapter(t *testing.T) {
	indexHTML := `<!doctype html>
<html><head><title>Mi Webcomic - Episodios</title></head>
<body>
  <header><img src="/assets/site-logo.png"><nav><a href="/about">About</a><a href="/donate">Donate</a></nav></header>
  <main class="episodes">
    <h1>Mi Webcomic</h1>
    <a href="/webcomic/ep01_intro.html"><img src="/thumbs/ep01.jpg" alt="Episode 1: Intro"></a>
    <a href="/webcomic/ep02_forest.html"><img src="/thumbs/ep02.jpg" alt="Episode 2: Forest"></a>
    <a href="/webcomic/ep03_castle.html"><img src="/thumbs/ep03.jpg" alt="Episode 3: Castle"></a>
    <a href="/webcomic/ep04_finale.html"><img src="/thumbs/ep04.jpg" alt="Episode 4: Finale"></a>
  </main>
  <footer><img src="/assets/patreon-banner.png"></footer>
</body></html>`

	insIdx := InspectHTML("https://example.org/webcomic/index.html", indexHTML)
	if insIdx.Kind != KindIndex {
		t.Fatalf("expected KindIndex, got %s (%s)", insIdx.Kind, insIdx.KindReason)
	}
	if len(insIdx.Chapters) != 4 {
		t.Fatalf("expected 4 chapters, got %d: %+v", len(insIdx.Chapters), insIdx.Chapters)
	}
	if len(insIdx.Images) != 0 {
		t.Fatalf("expected chapter thumbnails not to pollute content images, got %d", len(insIdx.Images))
	}

	chapterHTML := `<!doctype html>
<html><head><title>Episode 2: Forest</title></head>
<body>
  <header><img src="/assets/logo.png" width="120" height="40"><a href="/login">Login</a></header>
  <main class="comic-reader">
    <h1>Episode 2: Forest</h1>
    <img data-src="/comics/ep02/001.jpg" width="900" height="1400">
    <img data-original="/comics/ep02/002.jpg" width="900" height="1400">
    <img src="/comics/ep02/003.jpg" width="900" height="1400">
    <img src="/assets/emoji-smile.png" width="32" height="32">
  </main>
  <footer><img src="/assets/social-discord.png"></footer>
</body></html>`

	insCh := InspectHTML("https://example.org/webcomic/ep02_forest.html", chapterHTML)
	if insCh.Kind != KindChapter {
		t.Fatalf("expected KindChapter, got %s (%s)", insCh.Kind, insCh.KindReason)
	}
	if len(insCh.Images) != 3 {
		t.Fatalf("expected 3 content images (filtering logo/emoji/social), got %d: %+v", len(insCh.Images), insCh.Images)
	}
	if insCh.Images[0].URL != "https://example.org/comics/ep02/001.jpg" {
		t.Fatalf("expected lazy data-src resolved, got %q", insCh.Images[0].URL)
	}
}

func TestInspectHTMLDetectsOtherPage(t *testing.T) {
	otherHTML := `<!doctype html>
<html><head><title>Sobre el autor</title></head>
<body>
  <header><img src="/logo.png"></header>
  <main>
    <p>Hola, este es un blog de texto largo sin capítulos ni galería. Escribimos varios párrafos extensos explicando el proyecto, la licencia, los colaboradores, las herramientas libres y la historia detrás del sitio web para que supere claramente el umbral de artículo informativo.</p>
    <img src="/media/photo1.jpg" width="600" height="400">
    <img src="/media/photo2.jpg" width="600" height="400">
    <a href="/contact">Contacto</a>
  </main>
</body></html>`

	ins := InspectHTML("https://example.org/about/index.html", otherHTML)
	if ins.Kind != KindOther {
		t.Fatalf("expected KindOther for prose about page with 2 photos, got %s (%s)", ins.Kind, ins.KindReason)
	}

	// Verificar que enlaces variantes del mismo episodio (__hd / __sbs) no generen falsos capítulos
	epHTML := `<!doctype html><html><head><title>Episode 6</title></head><body><main>
		<a href="/webcomic/ep06_Test__hd.html">HD</a>
		<a href="/webcomic/ep06_Test__sbs.html">Side by side</a>
		<img src="/comics/ep06/P01.jpg"><img src="/comics/ep06/P02.jpg"><img src="/comics/ep06/P03.jpg">
	</main></body></html>`
	insEp := InspectHTML("https://example.org/webcomic/ep06_Test.html", epHTML)
	if insEp.Kind != KindChapter || len(insEp.Chapters) != 0 {
		t.Fatalf("expected KindChapter with 0 duplicate variant chapters, got kind=%s chaps=%d", insEp.Kind, len(insEp.Chapters))
	}
}

func TestParseRangeSelection(t *testing.T) {
	got, err := ParseRangeSelection("1-3, 5, 8-9", 10)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	want := []int{0, 1, 2, 4, 7, 8}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}

	all, err := ParseRangeSelection("todo", 4)
	if err != nil || len(all) != 4 {
		t.Fatalf("expected all 4, got %v err=%v", all, err)
	}
}

func TestFilterDominantSequenceDropsStrayFooterPromo(t *testing.T) {
	items := []fetchedImage{
		{cand: ImageCandidate{PathGroup: "cdn.test/ep1"}, width: 1000, height: 1500},
		{cand: ImageCandidate{PathGroup: "cdn.test/ep1"}, width: 1000, height: 1500},
		{cand: ImageCandidate{PathGroup: "cdn.test/ep1"}, width: 1000, height: 1500},
		{cand: ImageCandidate{PathGroup: "cdn.test/ep1"}, width: 1000, height: 1500},
		{cand: ImageCandidate{PathGroup: "cdn.test/other"}, width: 360, height: 300},
	}
	kept, dropped := filterDominantSequence(items)
	if len(kept) != 4 || dropped != 1 {
		t.Fatalf("expected 4 kept and 1 dropped, got kept=%d dropped=%d", len(kept), dropped)
	}
}

func TestPictureWebPAndHighQualityConversion(t *testing.T) {
	picHTML := `<!doctype html><html><head><title>Cap 10</title></head><body><main class="reader">
		<picture>
			<source type="image/avif" srcset="/ep10/001.avif">
			<source type="image/webp" srcset="/ep10/001.webp 1200w">
			<img src="data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7" width="1200" height="1800">
		</picture>
		<picture>
			<source type="image/webp" srcset="/ep10/002.webp">
			<img data-webp="/ep10/002.webp" width="1200" height="1800">
		</picture>
		<div style="background-image: url('/ep10/003.webp')"></div>
	</main></body></html>`

	ins := InspectHTML("https://example.org/cap-10", picHTML)
	if ins.Kind != KindChapter || len(ins.Images) != 3 {
		t.Fatalf("expected KindChapter with 3 webp images, got kind=%s imgs=%+v", ins.Kind, ins.Images)
	}
	if ins.Images[0].URL != "https://example.org/ep10/001.webp" {
		t.Fatalf("expected <picture><source type=image/webp> picked over avif/data-uri, got %q", ins.Images[0].URL)
	}

	// Crear un PNG de prueba con transparencia y convertir a JPG calidad 95 y PNG sin pérdida
	img := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			img.Set(x, y, color.NRGBA{R: 20, G: 120, B: 220, A: 200})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}

	jpgBytes, ext, conv, err := ConvertImageBytes(pngBuf.Bytes(), "png", "jpg", 95)
	if err != nil || ext != ".jpg" || !conv {
		t.Fatalf("expected PNG->JPG conversion, got ext=%s conv=%v err=%v", ext, conv, err)
	}
	cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(jpgBytes))
	if err != nil || fmtName != "jpeg" || cfg.Width != 20 || cfg.Height != 20 {
		t.Fatalf("invalid converted JPEG: fmt=%s cfg=%+v err=%v", fmtName, cfg, err)
	}

	pngOut, ext2, conv2, err := ConvertImageBytes(jpgBytes, "jpeg", "png", 95)
	if err != nil || ext2 != ".png" || !conv2 {
		t.Fatalf("expected JPG->PNG conversion, got ext=%s conv=%v err=%v", ext2, conv2, err)
	}
	cfg2, fmtName2, err := image.DecodeConfig(bytes.NewReader(pngOut))
	if err != nil || fmtName2 != "png" || cfg2.Width != 20 || cfg2.Height != 20 {
		t.Fatalf("invalid converted PNG: fmt=%s cfg=%+v err=%v", fmtName2, cfg2, err)
	}
}

func TestInspectURLSmartRendersJSGallery(t *testing.T) {
	if FindLocalBrowser() == "" {
		t.Skip("no local Edge/Chrome installed; skipping JS render test")
	}

	// Servidor local de prueba que simula una galería SPA pura en JavaScript (0 <img> en HTML estático)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cap/01" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html>
<html><head><title>Galeria SPA Cap 1</title></head>
<body>
  <main class="reader" id="app"></main>
  <script>
    setTimeout(() => {
      const app = document.getElementById('app');
      for (let i = 1; i <= 3; i++) {
        const img = document.createElement('img');
        img.src = '/img/page_0' + i + '.png';
        img.width = 600;
        img.height = 800;
        app.appendChild(img);
      }
    }, 150);
  </script>
</body></html>`))
			return
		}
		// Servir una imagen PNG válida de 600x800
		im := image.NewRGBA(image.Rect(0, 0, 600, 800))
		for y := 0; y < 800; y++ {
			for x := 0; x < 600; x++ {
				im.Set(x, y, color.RGBA{R: 240, G: 245, B: 250, A: 255})
			}
		}
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, im)
	}))
	defer srv.Close()

	// 1. HTML estático solo debe ver 0 imágenes
	staticIns, err := InspectURL(context.Background(), srv.URL+"/cap/01")
	if err != nil {
		t.Fatalf("static InspectURL err: %v", err)
	}
	if len(staticIns.Images) != 0 {
		t.Fatalf("expected 0 images in static HTML, got %d", len(staticIns.Images))
	}

	// 2. InspectURLSmart en modo "auto" debe activar Edge/Chrome y detectar las 3 imágenes dinámicas
	smartIns, err := InspectURLSmart(context.Background(), srv.URL+"/cap/01", "auto", func(s string) {
		t.Log("[JS]", s)
	})
	if err != nil {
		t.Fatalf("InspectURLSmart err: %v", err)
	}
	if !smartIns.UsedJS || smartIns.Kind != KindChapter || len(smartIns.Images) != 3 {
		t.Fatalf("expected JS render KindChapter with 3 images, got usedJS=%v kind=%s imgs=%d", smartIns.UsedJS, smartIns.Kind, len(smartIns.Images))
	}

	// 3. Descargar las imágenes renderizadas y verificar conversión a JPG 95%
	tmpOut := t.TempDir()
	opts := DefaultDownloadOptions()
	opts.ConvertFormat = "jpg"
	opts.MinBytes = 1000 // la imagen sólida de prueba se comprime mucho
	opts.Delay = 0
	res, err := DownloadInspectionImages(context.Background(), smartIns, tmpOut, "SPA_Test", opts)
	if err != nil || res.Saved != 3 || res.Converted != 3 {
		t.Fatalf("expected 3 saved & converted JPGs, got saved=%d conv=%d err=%v", res.Saved, res.Converted, err)
	}
}
