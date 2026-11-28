# Comic Suite — Descargador + Traductor (Manhua / Manhwa / Manga — Go Edition)

Herramienta nativa unificada en **Go** (`manhua-translator.exe`) con un **menú interactivo de consola** para:
1. **Descargar imágenes o capítulos por enlace** (discriminando automáticamente si la URL es un **capítulo/galería**, un **índice de capítulos** o una **página común**, y filtrando íconos, banners y miniaturas basura).
2. **Traducir carpetas completas** en **Chino (Manhua)**, **Coreano (Manhwa/Webtoon)** y **Japonés (Manga)** dejando las páginas limpias y maquetadas listas para leer.

## Idiomas y motores OCR soportados

* **Chino (`zh-CN`)** — Manhua · RapidOCR (`ch_PP-OCRv3`) · orden izquierda→derecha
* **Coreano (`ko`)** — Manhwa/Webtoon · PaddleOCR v5 nativo (`v5-korean-mobile`) · orden izquierda→derecha con espaciado Hangul
* **Japonés (`ja`)** — Manga · RapidOCR (`japan_PP-OCRv3`) · orden derecha→izquierda y soporte de texto vertical

## Cómo usar

1. Hacé doble clic en **`manhua-translator.exe`**.
2. Usá las flechas **↑ / ↓ + Enter** (o las teclas **`1–9, O, 0`**):
   * **[1]** Traducir todos los capítulos pendientes *(saltea los que ya tradujiste antes)*
   * **[2]** Elegir un capítulo puntual para traducir
   * **[3]** **Descargar capítulos / imágenes desde enlace (Web)** *(guarda directo en `entrada\` numerado `001.jpg`, `002.jpg`...)*
   * **[4]** Re-traducir todo desde cero
   * **[5]** Cambiar idioma **ORIGEN** (**Chino ↔ Coreano ↔ Japonés**)
   * **[6]** Cambiar idioma **DESTINO** (**Inglés ↔ Español**)
   * **[7]** Configurar motor, formato y **API Key gratuita de Gemini** (para traducción contextual tipo oficial)
   * **[8]** Ver / editar el glosario de nombres (`glosario.json`)
   * **[9]** Ver auditoría de calidad QA (puntajes y correcciones automáticas)
   * **[O]** Abrir la carpeta `salida\` en el Explorador para leer
   * **[0]** Salir

## Modo consola directo (opcional)

```powershell
# Inspeccionar si un enlace es capítulo, índice o página común (sin descargar)
.\manhua-translator.exe --download "https://ejemplo.org/serie" --inspect

# Descargar un capítulo o galería convirtiendo automáticamente WebP a PNG sin pérdida (o JPG 95%)
# (Si el HTML estático no trae imágenes, activa automáticamente renderizado JS con Edge/Chrome local;
#  podés forzarlo con --js o desactivarlo con --no-js)
.\manhua-translator.exe --download "https://ejemplo.org/ep01" --name Mi_Cap --format png

# Convertir todos los archivos .webp que ya guardaste manualmente en entrada\ a PNG sin pérdida (o jpg)
.\manhua-translator.exe --convert-webp png

# Descargar un rango de capítulos desde un índice y traducirlos automáticamente
.\manhua-translator.exe --download "https://ejemplo.org/serie" --range 1-3 --format jpg --auto --from ja --lang es

# Traducir lo que ya tenés en entrada\
.\manhua-translator.exe --auto --from ko --lang es
```

## Cómo recompilar (si tocás código Go)

El proyecto incluye Go portable en `.toolchain\go\bin\go.exe`:

```powershell
powershell -ExecutionPolicy Bypass -File .\build.ps1
```
