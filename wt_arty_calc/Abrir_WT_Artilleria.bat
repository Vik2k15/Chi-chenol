@echo off
title WT Fire-Control - Calculadora de Artilleria
cd /d "%~dp0"
echo ============================================================
echo   WT Fire-Control - Calculadora de Artilleria (War Thunder)
echo   Cerra esta ventana (X) o Ctrl+C para apagar el programa.
echo ============================================================
echo.
node server.ts
if errorlevel 1 (
  echo.
  echo [ERROR] No se pudo iniciar el servidor.
  pause
)
