# Carpeta `heightmaps/` (Relieve de mapas)

Colocá acá cualquier archivo `<mapa>.json` con la matriz de elevación del mapa para habilitar la lectura automática de altura `Z` y detección real de colinas en la trayectoria.

Formato esperado:
```json
{
  "id": "avg_poland",
  "name": "Polonia",
  "width": 128,
  "height": 128,
  "minZ": 0,
  "maxZ": 95,
  "grid": [12.4, 12.6, "... (width * height valores en metros)"]
}
```

Además, las notas de cotas que guardes desde la interfaz web se guardan automáticamente en `custom_notes.json` dentro de esta carpeta.
