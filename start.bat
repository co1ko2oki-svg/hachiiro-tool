@echo off
cd /d "%~dp0"
if not exist "HachiiroTool.exe" (
    call "build.bat"
    if errorlevel 1 exit /b 1
)
start "" "HachiiroTool.exe"
