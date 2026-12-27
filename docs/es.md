# Warigari · Español

[English](../README.md) · [한국어](ko.md) · [简体中文](zh-Hans.md) · [हिन्दी](hi.md) · [Español](es.md) · [Français](fr.md) · [Instalación](install.md) · [Guía de UI](ui-guide.md) · [Contrato CLI](contracts/cli.md) · [Migración](device-migration.md) · [Automatización](automation-guide.md) · [Contribuir](../CONTRIBUTING.md)

Warigari mantiene portátil la estructura de proyectos de desarrollo entre equipos. Escanea carpetas locales, organiza repositorios Git sin sobrescribir archivos, sincroniza el catálogo mediante un repositorio privado de GitHub o archivos sin conexión y restaura los espacios de trabajo en otro equipo mediante planes revisados.

Versión actual: `v1.38.0` (MIT). Plataformas: Linux, macOS y Windows (x64 y ARM64).

## Características principales

- **Espacios de trabajo y descubrimiento** — Múltiples espacios de trabajo con un valor predeterminado por equipo; el escaneo se detiene en cada repositorio Git, respeta `.warigariignore` y registra clones de GitHub (incluidos forks) y GitLab.com.
- **Organización local segura** — Movimientos de categorías y repositorios, eliminación conservando archivos, cuarentena recuperable, resolución de conflictos de ubicación e historial persistente con reanudación y cancelación, sin sobrescribir carpetas existentes.
- **Operaciones Git** — `status`, `clone`, `fetch`, `pull` solo fast-forward y `push` normal de forma selectiva o por lotes, además de revisión previa en la primera publicación. Sin force-push, auto-stash, auto-merge ni auto-rebase.
- **Sincronización y traspaso** — Catálogo privado en GitHub con subida/descarga manual, descarga automática, subida automática opcional, revisión de conflictos por entrada, sesiones de trabajo y perfiles de restauración fijados a commits exactos.
- **Configuración inicial y transferencia sin conexión** — Configuración reanudable (hasta 2.048 proyectos en grupos de 128), comprobación de salud y comparación de ubicaciones, actualización del espacio con reintento de proyectos fallidos, importación/exportación `.repos` y ZIPs de transferencia Git completos o incrementales.
- **Entornos y bóveda de credenciales** — Inspección de runtimes (`node`, `python`, `bun`, `go`), instalaciones aisladas con `mise`, activación mediante `.warigari-environment.json` (`environment shell`/`exec`) y bóveda cifrada respaldada por el llavero del sistema.
- **CLI, UI local y automatización** — Comandos equivalentes `wrgr`/`warigari`, interfaz web Svelte integrada (`wrgr ui`, en `en`, `ko`, `zh-Hans`, `hi`, `es` y `fr`), ejecución JSON estricta validada por esquemas y actualizaciones verificadas para npm, pnpm, Bun y archivos directos.

La transferencia de archivos sin confirmar entre equipos está fuera del alcance.

## Instalación y compilación desde fuente

Usa los archivos ejecutables de GitHub Releases o compila desde el código fuente. El lanzador de paquetes globales requiere Node.js `>=24`; los ejecutables ZIP directos incluyen la UI y no requieren Node.js ni Go. Git y `gh` solo son necesarios para los flujos de Git y GitHub.

```sh
# Comprobar y aplicar actualizaciones
wrgr upgrade --check
wrgr upgrade --yes

# Compilar y ejecutar desde fuente (Go 1.27.5, Node.js >=24, Bun 1.4.5)
bun install --frozen-lockfile
bun run build
bun run cli version --json
bun run cli ui
```

En entornos sin navegador usa `bun run cli ui --no-open` y abre el archivo privado impreso en la terminal (no lo compartas). Consulta [install.md](install.md).

## Flujos habituales

```sh
# Espacio de trabajo y escaneo
bun run cli workspace create --name Default --root /absolute/existing/projects --plan --json
bun run cli plan apply plan_<uuid> --json --non-interactive
bun run cli scan --workspace ws_<uuid> --json

# Sincronización y restauración
bun run cli sync connect --repository owner/private-catalog --plan --json
bun run cli sync upload --plan --json
bun run cli sync download --plan --json
bun run cli workspace attach --workspace ws_<uuid> --root /absolute/existing/projects --plan --json

# Configuración, actualización, salud y transferencia sin conexión
wrgr setup inspect --json
wrgr workspace update -w ws_<uuid> --check --json
wrgr workspace health --workspace ws_<uuid> --locations --json
wrgr transfer export --workspace ws_<uuid> --repo repo_<uuid> --output dev.warigari --json
wrgr environment inspect --workspace ws_<uuid> --repo repo_<uuid> --json

# Automatización JSON
bun run cli schema --json --non-interactive
bun run cli request --file request.json --json --non-interactive
```

## Verificación y documentación

```sh
bun run check
bun run test
bunx playwright install chromium
bun run test:e2e
```

Las pruebas usan carpetas temporales y transportes Git locales. Consulta la documentación completa en el [README en inglés](../README.md), la [guía de UI](ui-guide.md), el [contrato CLI](contracts/cli.md), la [guía de migración](device-migration.md) y la [guía de automatización](automation-guide.md). Licencia: [MIT](../LICENSE).
