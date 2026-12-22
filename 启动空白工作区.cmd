@echo off
setlocal
cd /d "%~dp0"
title QuoteFlow Workspace
set "QUOTEFLOW_DATABASE_URL="
set "QUOTEFLOW_CONTAINER="
set "QUOTEFLOW_PORT=8788"
set "QUOTEFLOW_DATA=data\business.json"
set "QUOTEFLOW_EMPTY=1"
if not exist "QuoteFlow.exe" goto :build
start "" "http://127.0.0.1:8788/"
"QuoteFlow.exe"
exit /b
:build
echo Run build.ps1 first.
pause
