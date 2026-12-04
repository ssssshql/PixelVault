@echo off
REM Build the gpix desktop app.
REM
REM Two flags are load-bearing:
REM   -tags production  Wails v2 otherwise compiles its "default" stub, which
REM                     refuses to run and shows a dialog titled "Error".
REM   -H windowsgui     links as a GUI subsystem binary so no console window
REM                     appears alongside the app.

setlocal
cd /d "%~dp0"

echo [1/3] generating icon resources...
if not exist gui\app.ico (
  python tools\make-icon.py || exit /b 1
)
go-winres make --in gui\winres\winres.json --out gui\rsrc >nul || exit /b 1

echo [2/3] building frontend...
pushd gui\frontend
call npm run build || (popd & exit /b 1)
popd

echo [3/3] building gpix.exe...
set GOTOOLCHAIN=local
set CGO_ENABLED=0
go build -tags production -trimpath ^
  -ldflags "-s -w -H windowsgui" ^
  -o dist\gpix.exe .\gui || exit /b 1

echo done: dist\gpix.exe
