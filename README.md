# SDV · Sistema de Versiones

**SDV es una plataforma Git autoalojada para equipos pequeños.** Organizá repositorios en grupos y proyectos, revisá cambios, ejecutá pipelines y publicá imágenes Docker. Los agentes pueden trabajar por MCP o API HTTP con permisos por grupo, proyecto o aplicación.

La aplicación está escrita en Go. El mismo binario sirve la interfaz web, Git por HTTP y SSH, y el servidor MCP. MySQL almacena los metadatos. El runner y el registro de imágenes son opcionales.

> **Beta para equipos de confianza.** SSH permite clonar y descargar cambios. Para subir código usá HTTP(S). El runner interpreta un subconjunto de GitLab CI. El despliegue en Swarm está preparado y requiere validación en el clúster de destino.

[Instalación y Swarm](docs/despliegue.md) · [Guía de uso](docs/uso.md) · [Pipelines](docs/pipelines.md) · [Despliegues en dev](docs/workers.md) · [Agentes MCP](docs/mcp.md)

## Inicio rápido

Necesitás Docker Engine con contenedores Linux, Docker Compose con soporte para `--wait`, una terminal POSIX y OpenSSL. Ejecutá los comandos desde la raíz del repositorio clonado.

```sh
./start
cat .secrets/admin_password
```

1. Abrí [http://localhost:3080](http://localhost:3080) e ingresá con el usuario **admin** y la contraseña generada.
2. Cambiá la contraseña desde el menú de cuenta. El archivo conserva únicamente la contraseña inicial.
3. Para sumar [administradores globales](docs/uso.md#administradores-globales), entrá en **Usuarios** y elegí **Hacer administrador**.
4. Creá un grupo y un proyecto. Copiá la URL de clonación directamente desde el proyecto.

El primer inicio construye la imagen, genera los secretos y levanta MySQL 8.4 localmente. También podés [usar MySQL externo](docs/despliegue.md#mysql-externo) desde el primer arranque.

| Comando | Servicios que inicia |
| --- | --- |
| `./start` | SDV y MySQL local, salvo que configures una base externa |
| `./start --profile images` | Agrega el registro de imágenes |
| `./start --profile ci` | Agrega el runner |
| `./start --profile ci --profile images` | Activa los dos servicios opcionales |

> El runner controla el daemon Docker del host mediante su socket. Habilitalo únicamente para código de confianza. En Swarm, asignale un worker dedicado.

Para comprobar el estado o detener la instalación sin borrar volúmenes, usá los siguientes comandos.

```sh
curl -fsS http://localhost:3080/health
docker compose --profile '*' ps
docker compose --profile '*' down
```

## Configuración

Copiá [`.env.example`](.env.example) a `.env` y descomentá los ajustes que necesites. Por ejemplo, para publicar Git e imágenes en dominios distintos con el registro incluido, configurá estas variables y ejecutá `./start --profile images` detrás del proxy HTTPS.

```dotenv
PUBLIC_URL=https://git.ejemplo.com
REGISTRY_PUBLIC_URL=https://imagenes.ejemplo.com
REGISTRY_URL=http://registry:5000
```

Enviá `/v2/` del dominio de imágenes a **SDV** para que compruebe los permisos. La [guía de despliegue](docs/despliegue.md) explica cómo conectar MySQL externo, usar otro backend de imágenes, ajustar los recursos y desplegar con `./swarm`. Guardá las contraseñas en archivos privados o Docker Secrets.

## Cómo se organiza el código

```text
empresa/                  Grupo
└── desarrollo/           Subgrupo
    ├── portal            Proyecto con repositorio Git propio
    └── tienda/           Proyecto que agrupa aplicaciones
        ├── api           Aplicación con repositorio Git
        └── web           Aplicación con repositorio Git
```

Cada **proyecto** nuevo tiene un repositorio Git propio por defecto. Si tenés varios repositorios relacionados, podés agregar **aplicaciones** independientes o elegir **Solo agrupar aplicaciones** al crear el proyecto. Cada repositorio tiene su propio historial, solicitudes de fusión, pipelines e imágenes. Los permisos se heredan desde los niveles superiores.

```sh
git clone http://localhost:3080/empresa/desarrollo/portal.git
git clone http://localhost:3080/empresa/desarrollo/tienda/web.git
```

Para un proyecto existente sin repositorio propio usá **Activar repositorio Git** o la herramienta MCP `enable_project_repository`. Se crea un repositorio vacío y se mantienen las aplicaciones existentes.

## Despliegues en desarrollo

SDV permite construir, probar y publicar imágenes con un worker `builder` y actualizar servicios de Swarm con un `deployer-dev` separado. Cada repositorio declara su intención en `.sdv-deploy.yml`. Una política externa limita el destino. Por defecto un administrador global aprueba cada digest desde Pipelines. En dev se puede habilitar la aprobación automática por regla con `auto_approve: true`. Está deshabilitado por defecto. Consultá la [guía de configuración y recuperación](docs/workers.md).

## Funcionalidades

| Área | Qué incluye |
| --- | --- |
| Repositorios | Ramas, historial, archivos con resaltado de sintaxis y README en Markdown |
| Revisión | Diferencias entre ramas o commits, Merge Requests y detección de conflictos |
| CI/CD | Ejecución en contenedores de trabajos definidos en `.gitlab-ci.yml` o `.sdv.sh` |
| Imágenes | Registro Docker con autenticación, etiquetas y permisos por repositorio |
| Agentes MCP | API HTTP y MCP con acceso gradual a Git, Merge Requests, CI, imágenes, estructura y usuarios |
| Despliegue | Docker Compose local y stack para Docker Swarm con MySQL externo |

## Puertos y datos

| Servicio | Dirección local predeterminada |
| --- | --- |
| Web, Git HTTP y registro Docker | `localhost:3080` |
| Git SSH de lectura | `ssh://git@localhost:2223` |
| Catálogo de herramientas con token Bearer | `http://localhost:3080/api/v1/tools` |
| MCP por Streamable HTTP | `http://localhost:3080/mcp` |

Compose publica los puertos sobre la interfaz local. MySQL y el registro interno quedan dentro de las redes de Docker. Conservá **la base de datos, los volúmenes de repositorios e imágenes y el directorio privado `.secrets/`** como un conjunto. Antes de migrar o actualizar, consultá la [guía de despliegue](docs/despliegue.md).

## Desarrollo y pruebas

Para trabajar con el código fuente necesitás Go 1.25 o compatible y Git. Los archivos de interfaz se incorporan al binario durante la compilación.

```sh
go mod verify
go test ./...
go vet ./...
docker build -t sdv:local .
```

El [flujo de GitHub Actions](.github/workflows/ci.yml) verifica el código, los scripts, Compose y Swarm, y construye la imagen. La prueba de integración `./verify` se ejecuta por separado en una [instancia descartable](docs/uso.md#prueba-de-integración).

## Límites de la beta

No hay protección de ramas, aprobaciones obligatorias, copias automáticas ni alta disponibilidad. Antes de exponer el servicio a Internet, revisá el acceso, el proxy HTTPS, los límites de solicitudes, el aislamiento de CI y el procedimiento de restauración.

El resaltado de código utiliza Highlight.js. Su licencia BSD de tres cláusulas se conserva en [highlight.min.js](highlight.min.js).
