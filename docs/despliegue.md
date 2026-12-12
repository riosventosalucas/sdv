# Despliegue y operación

[Volver al README](../README.md)

## Docker Compose

Desde la raíz ejecutá `./start`. El nombre de proyecto Compose predeterminado es `sdv`. El script crea las claves faltantes y levanta la base local cuando no exportaste `MYSQL_ADDR`. Si un puerto está ocupado, exportá los valores alternativos antes de iniciar y conservalos para los próximos comandos.

```sh
export SDV_HTTP_PORT=13080 SDV_SSH_PORT=12223
./start --profile ci --profile images
```

Usá el nombre de host `localhost` para que el origen del navegador coincida con la configuración de la web. La URL de este ejemplo es `http://localhost:13080`. Si ya habilitaste los servicios opcionales, omitir los perfiles en otro arranque no detiene los contenedores existentes. Para pausarlos usá `docker compose stop runner registry`.

| Variable | Valor inicial en Compose | Función |
| --- | --- | --- |
| SDV_HTTP_PORT | 3080 | Web, Git HTTP, MCP y registro |
| SDV_SSH_PORT | 2223 | Puerto SSH publicado en el host |
| SDV_IMAGE | sdv:local | Etiqueta de la imagen de la app |
| MYSQL_ADDR | mysql:3306 | Servidor y puerto de la base |
| MYSQL_USER / MYSQL_DATABASE | sdv | Usuario y nombre de la base |
| MYSQL_TLS | false | Verificación TLS, habilitada por defecto en Swarm |
| CI_IMAGES | alpine:3.23 | Imágenes permitidas por el runner |

## MySQL externo

En una instalación nueva creá una base exclusiva llamada sdv y un usuario limitado a esa base con permisos CREATE, REFERENCES, SELECT, INSERT, UPDATE y DELETE. El servicio crea las tablas al arrancar. El servidor debe ser accesible desde el contenedor. No uses localhost para referirte al host.

```bash
export MYSQL_ADDR=mysql.interno.example:3306 MYSQL_USER=sdv MYSQL_DATABASE=sdv MYSQL_TLS=true
mkdir -p .secrets && chmod 700 .secrets
read -rs -p 'Contraseña de MySQL ' clave
printf '%s' "$clave" > .secrets/mysql_password
unset clave
./start --profile ci --profile images
```

Usá un certificado confiable para el nombre del servidor. La base local usa red Docker interna sin publicar 3306. Si vas a migrar una instalación que ya tiene datos, detené las escrituras y trasladá la base completa antes de apuntar al nuevo servidor. Conservá también los volúmenes repos e images.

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
docker stack config -c stack.yml
```

En el manager creá una sola vez los secretos desde archivos privados preparados para producción. Usá claves nuevas, independientes del entorno local. La contraseña inicial de admin debe tener entre 12 y 72 bytes. El token del runner debe ser aleatorio, por ejemplo generado con `openssl rand -hex 32`.

```sh
docker secret create sdvlite_mysql_password /ruta/privada/mysql_password
docker secret create sdvlite_admin_password /ruta/privada/admin_password
docker secret create sdvlite_runner_token /ruta/privada/runner_token
docker stack deploy --with-registry-auth -c stack.yml sdvlite
docker stack ps sdvlite
```

Configurá el proxy para enviar el dominio completo a http://sdvlite_app:8080 preservando Host y Authorization, incluyendo `/v2/`, `/ci/` y `/mcp`. Ajustá los límites de cuerpo y tiempos de espera. No expongas el puerto del registro directamente. Para Git y Docker usá el dominio público con HTTPS. Verificá /health y un push real.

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

Al actualizar desde la primera versión de SDV hacé una copia de MySQL antes del primer arranque. La migración requiere temporalmente permisos ALTER, CREATE e INSERT sobre nodes. Cada proyecto anterior recibe una app llamada principal. Sus rutas Git y Docker originales se conservan, al igual que el historial de ejecuciones. Usá las rutas que muestra la aplicación. Los proyectos nuevos empiezan vacíos.

## Consumo

Compose limita la aplicación a 192 MiB, MySQL a 512 MiB, el registro a 96 MiB y el runner a 112 MiB. Cada trabajo tiene su propio límite de 128 MiB. Son límites de configuración. Para medir el consumo en tu entorno usá `docker stats --no-stream`.
