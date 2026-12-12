# Despliegue y operación

[Volver al README](../README.md)

## Docker Compose

En una instalación nueva ejecutá `cp .env.example .env`. Editá `.env` y ejecutá `./start`. Las variables exportadas tienen prioridad. Los scripts usan Docker Compose para interpretar el archivo. El nombre de proyecto predeterminado es `sdv`. Podés guardar los perfiles opcionales en `COMPOSE_PROFILES=ci,images`. Para detener un servicio que ya estaba activo usá `docker compose --profile "*" stop runner registry` indicando los servicios que quieras detener.

| Ajuste | Efecto |
| --- | --- |
| `PUBLIC_URL` | Origen web, Git HTTP y MCP. Por defecto se usa `http://localhost:3080` con el puerto elegido |
| `SDV_BIND_IP`, `SDV_HTTP_PORT` | Dirección de escucha de Compose para ambos puertos y puerto web publicado. Valores iniciales 127.0.0.1 y 3080 |
| `SDV_SSH_HOST`, `SDV_SSH_PORT` | Host anunciado para clonar y puerto publicado. Por defecto se usa el host web y 2223 |
| `SDV_REPOS_STORAGE`, `SDV_DATABASE_STORAGE`, `SDV_IMAGES_STORAGE` | Volúmenes predeterminados o rutas absolutas del host. Prepará las rutas con permisos de escritura, UID 10001 para repos |
| `SDV_*_MEMORY`, `GOMEMLIMIT`, `GOMAXPROCS` | Límites de los contenedores, objetivo de memoria y paralelismo de Go |
| `CI_JOB_MEMORY`, `CI_JOB_CPUS`, `CI_JOB_PIDS` | Límites de cada trabajo. Por defecto 128m, 0.5 CPU y 64 procesos |

Usá el origen exacto del navegador, con esquema y puerto si corresponde. Al cambiar la ubicación de un volumen trasladá primero los datos. El cambio de ruta por sí solo no los copia.

## Registro de imágenes con dominio propio

```dotenv
PUBLIC_URL=https://git.ejemplo.com
REGISTRY_PUBLIC_URL=https://imagenes.ejemplo.com:5443
REGISTRY_URL=http://registry:5000
```

- `REGISTRY_PUBLIC_URL` define lo que la interfaz muestra para Docker. Si lo omitís, se usa `PUBLIC_URL`. En el ejemplo, el comando es `docker login imagenes.ejemplo.com:5443`. Las URLs se configuran con esquema, sin credenciales ni rutas.
- Configurá DNS y TLS en tu proxy. Enviá `/v2/` del dominio de imágenes al puerto **8080 de app** (en Compose, al puerto HTTP publicado). Conservá la ruta completa, la consulta, Host y Authorization. Permití cargas grandes y los métodos PATCH, POST y PUT. El puerto público del dominio lo escucha el proxy.
- `REGISTRY_URL` es el destino privado de SDV. Para el incluido activá `images` en Compose. Para uno externo usá, por ejemplo, `https://distribucion.interna.ejemplo.com`, omití el perfil `images` y en Swarm elegí `SDV_REGISTRY_REPLICAS=0`.
- El backend debe aceptar la API Docker Registry V2 desde SDV sin pedir autenticación adicional. Mantenelo en una red privada accesible solo por SDV. SDV valida permisos y elimina las credenciales del usuario antes de reenviar las solicitudes. Un proveedor que exige su propio login o tokens necesita integración adicional. Cambiar el backend no migra las imágenes.

## MySQL externo

En una instalación nueva creá una base exclusiva y un usuario limitado a esa base con permisos CREATE, REFERENCES, SELECT, INSERT, UPDATE y DELETE. El servicio crea las tablas al arrancar. El servidor debe ser accesible desde el contenedor. No uses localhost para referirte al host.

```bash
# En .env
MYSQL_HOST=mysql.interno.example
MYSQL_PORT=3306
MYSQL_USER=sdv
MYSQL_DATABASE=sdv
MYSQL_TLS=true
MYSQL_PASSWORD_NAME=mysql_remoto
```

Para Compose guardá la clave en el archivo indicado dentro de `.secrets/`. Para Swarm usá Docker Secrets como se explica más abajo.

```bash
mkdir -p .secrets && chmod 700 .secrets
read -rs -p 'Contraseña de MySQL ' clave
printf '%s' "$clave" > .secrets/mysql_remoto
unset clave
./start --profile ci --profile images
```

Si definís `MYSQL_ADDR=host:puerto`, tiene prioridad sobre `MYSQL_HOST` y `MYSQL_PORT`. Con cualquiera de esas dos formas, `./start` omite el perfil local. TLS está activo por defecto para bases externas. Usá un certificado válido para el nombre del servidor. Para una CA privada agregá `MYSQL_CA_FILE=./.secrets/mysql-ca.pem` con el certificado público PEM legible por el contenedor. Los scripts incluyen automáticamente `mysql-ca.yml`. Si rotás la CA en Swarm, cambiá también la versión de la config `mysql_ca_v1`.

En Compose el nombre de archivo predeterminado es `mysql_password`. Usá uno diferente para la base externa si ya tenés una instalación local. En MySQL local, usuario y base solo se inicializan al crear el volumen. Para limitar las conexiones ajustá `MYSQL_MAX_OPEN` y `MYSQL_MAX_IDLE`. Los tiempos aceptan unidades como `4s` y `4m`. Revisá los valores de reintento y espera en [la plantilla](../.env.example).

La base local usa red Docker interna sin publicar 3306. Si vas a migrar una instalación que ya tiene datos, detené las escrituras y trasladá la base completa antes de apuntar al nuevo servidor. Conservá también los volúmenes repos e images.

## Docker Swarm con MySQL externo

Usá un registro de distribución preexistente accesible por los nodos para publicar la imagen de SDV. Prepará una red overlay externa compartida con tu proxy HTTPS. El nodo de datos necesita acceso a MySQL desde esa red o desde otra red que agregues a app. El worker debe resolver y alcanzar el dominio HTTPS.

```sh
export SDV_IMAGE=registry.example.com/infra/sdv:0.1
export SDV_DOMAIN=git.example.com SDV_PROXY_NETWORK=proxy
export MYSQL_ADDR=mysql.example.com:3306 MYSQL_USER=sdv MYSQL_DATABASE=sdv MYSQL_TLS=true
docker build -t "$SDV_IMAGE" .
docker push "$SDV_IMAGE"
docker node update --label-add sdv_lite_data=true nodo-datos
docker node update --label-add sdv_lite_ci=true nodo-worker
./swarm config
```

Los scripts `./swarm config` y `./swarm deploy` también leen `.env` si tenés Docker Compose instalado en el manager. `PUBLIC_URL` con HTTPS tiene prioridad sobre `SDV_DOMAIN`. Para omitir el runner configurá `SDV_RUNNER_REPLICAS=0`. El secreto de MySQL se selecciona con `SDV_MYSQL_SECRET`. El nombre del stack se configura con `SDV_STACK`.

En el manager creá una sola vez los secretos desde archivos privados preparados para producción. Usá claves nuevas, independientes del entorno local. La contraseña inicial de admin debe tener entre 12 y 72 bytes. El token del runner debe ser aleatorio, por ejemplo generado con `openssl rand -hex 32`.

```sh
docker secret create sdvlite_mysql_password /ruta/privada/mysql_password
docker secret create sdvlite_admin_password /ruta/privada/admin_password
docker secret create sdvlite_runner_token /ruta/privada/runner_token
./swarm deploy
docker stack ps sdvlite
```

Configurá el proxy para enviar el dominio completo a http://sdvlite_app:8080 preservando Host y Authorization, incluyendo `/v2/`, `/ci/` y `/mcp`. Ajustá los límites de cuerpo y tiempos de espera. No expongas el puerto del registro directamente. Para Git usá el dominio público con HTTPS. Verificá /health y un push real.

Etiquetá un único nodo de datos. Hay una réplica de app y otra de registry con volúmenes locales, sin alta disponibilidad. Las copias deben incluir la base MySQL, repos, images y secretos con escrituras detenidas. El stack se validó con docker stack config, pendiente de probar en un clúster real.

El puerto 2223 de SSH requiere acceso TCP directo. Limitá las redes permitidas. Si modificás el script del runner en Swarm, asigná otro nombre a la config en `stack.yml` y a su referencia en el servicio.

## Datos y actualizaciones

| Datos | Ubicación |
| --- | --- |
| Usuarios, permisos, sesiones, solicitudes, pipelines y metadatos | MySQL, volumen `database` si usás la base local |
| Repositorios Git y clave SSH del servidor | Volumen `repos` |
| Imágenes Docker | Volumen `images` |
| Credenciales de arranque | Directorio `.secrets/` o Docker Secrets en Swarm |

Para un respaldo consistente, esperá a que terminen los trabajos y detené el runner, la aplicación y el registro. Conservá una copia de MySQL y de ambos volúmenes junto con los secretos en almacenamiento privado. Probá la restauración en un entorno separado. El comando `docker compose down -v` borra los volúmenes.

Al actualizar desde la primera versión de SDV hacé una copia de MySQL antes del primer arranque. La migración requiere temporalmente permisos ALTER, CREATE e INSERT sobre nodes. Los proyectos de la primera versión conservan sus rutas Git y Docker y el historial de ejecuciones. Si ya usabas proyectos con aplicaciones, la actualización no los modifica. Para habilitar un repositorio vacío en un proyecto existente usá **Activar repositorio Git**. Si una aplicación anterior ya usa esa ruta, conservá su URL. Después del despliegue reconectá los clientes MCP para actualizar el catálogo de herramientas.

## Consumo

Compose limita la aplicación a 192 MiB, MySQL a 512 MiB, el registro a 96 MiB y el runner a 112 MiB. Cada trabajo tiene su propio límite de 128 MiB. Son límites de configuración. Para medir el consumo en tu entorno usá `docker stats --no-stream`.
