@echo off
setlocal
cd /d "%~dp0"
title QuoteFlow Demo
set "QUOTEFLOW_DATABASE_URL="
set "QUOTEFLOW_CONTAINER="
set "QUOTEFLOW_PORT=8787"
set "QUOTEFLOW_DATA=data\workspace.json"
set "QUOTEFLOW_EMPTY=0"
if not exist "QuoteFlow.exe" goto :build
start "" "http://127.0.0.1:8787/"
"QuoteFlow.exe"
exit /b
:build
echo Run build.ps1 first.
pause
