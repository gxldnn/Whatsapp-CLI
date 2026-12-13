# Whatsapp-CLI

Whatsapp-CLI es un cliente de WhatsApp para terminal desarrollado en Go. Permite gestionar conversaciones mediante una interfaz de texto (TUI), utilizando el sistema de dispositivos vinculados de WhatsApp.

## Compatibilidad

El proyecto está desarrollado con tecnologías multiplataforma y está orientado a funcionar en:

- Windows
- Linux
- macOS

**Estado de compatibilidad:** actualmente, WaCLI solo ha sido probado en Windows 11. El funcionamiento en Linux y macOS todavía no ha sido verificado. Trabajando aun en nuevas versiones

La visualización de imágenes, fotografías de perfil y stickers puede variar según la terminal utilizada.

## Requisitos

- Go para compilar desde el código fuente.
- Cuenta activa de WhatsApp.
- Conexión a Internet.
- Terminal compatible con Unicode y ANSI.

## Compilación

```bash
git clone https://github.com/gxldnn/Whatsapp-CLI.git
cd Whatsapp-CLI
go build -o wacli .
```

En Windows:

```powershell
go build -o wacli.exe .
```

## Conexión

La autenticación se realiza mediante un código QR, utilizando la biblioteca [whatsmeow](https://github.com/tulir/whatsmeow). No requiere mantener WhatsApp Web abierto.

## Privacidad

Los datos necesarios para el funcionamiento se almacenan localmente. Se recomienda proteger la base de datos y realizar copias de seguridad.

## Aviso

WaCLI es un proyecto independiente y no está afiliado oficialmente a WhatsApp ni a Meta.
