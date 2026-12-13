@echo off
if not exist go.mod go mod init Whats-GoCLI
go mod tidy
go build -ldflags "-s -w" -o Whats-GoCLI.exe .
if %errorlevel%==0 (echo.& echo Listo: Whats-GoCLI.exe) else (echo.& echo Hubo errores al compilar)
pause
