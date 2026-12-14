# Despliegues aprobados en desarrollo

[Volver al README](../README.md) · [Instalar SDV en Swarm](despliegue.md)

SDV deja los despliegues deshabilitados hasta que el operador configura `SDV_POLICY_FILE`. Al actualizar la imagen, la aplicación crea la tabla MySQL `deployments` y conserva los pipelines existentes. No se instalan reglas ni se modifica ningún stack de destino automáticamente.

## Recorrido de un cambio

1. Un push, una fusión o una ejecución manual en la rama indicada lee `.sdv-deploy.yml` del commit. SDV compara el manifiesto con la política central. Una solicitud sin autorización queda en error. Otras ramas con un manifiesto válido continúan con su CI normal.
2. Si hay trabajos aplicables de `.gitlab-ci.yml` o `.sdv.sh`, el runner existente debe completarlos correctamente. Si no los hay, la construcción se encola directamente.
3. **builder** recibe un archivo Git del commit, construye el Dockerfile de la raíz, ejecuta la prueba dentro de la imagen sin red y publica solo si pasa. La etiqueta combina SHA e ID de pipeline. El resultado incluye el digest SHA-256 del registry.
4. Por defecto, en **Pipelines**, un administrador global abre la ejecución, revisa commit, imagen, migraciones y stack y elige **Aprobar despliegue en dev** o **Rechazar**. Con `auto_approve: true` en la regla central de dev, SDV aprueba el digest automáticamente. El manifiesto del repo no puede elegir el modo de aprobación.
5. **deployer-dev** solo recibe trabajos aprobados. SDV revalida la punta de la rama y la política al entregar el trabajo. El worker comprueba su copia de la regla y las etiquetas del servicio. Si hay migraciones ejecuta la imagen por digest con los argumentos definidos por el operador. Solo al terminar correctamente actualiza la imagen del servicio existente con `docker service update`, espera la convergencia y comprueba la referencia final.

El worker actualiza **un servicio de un stack existente**. No crea stacks, no aplica archivos Compose del repo ni acepta órdenes para el host. El único entorno admitido es `dev`. El nombre del stack debe coincidir exactamente con la política y el manifiesto. Puede llevar o no el sufijo `-dev`. El deployer verifica el namespace de Swarm y las etiquetas `sdv.environment=dev` y `sdv.repository` antes de ejecutar migraciones o actualizar el servicio.

Si el stack ya existe, conservá su nombre, su volumen y su upstream. Para usar un stack sin sufijo, actualizá la app y las imágenes de **builder** y **deployer-dev** antes de cargar la regla. Las versiones anteriores de los tres componentes exigen el sufijo al leer la política. El runner de CI no requiere cambios.

## 1. Manifiesto del repositorio

Copiá [el ejemplo](../examples/deploy/.sdv-deploy.yml) a la raíz de la rama que vas a desplegar. Adaptá la prueba a la imagen real.

```yaml
branch: dev
environment: dev
image: imagenes.ejemplo.com/empresa/saas/tienda
stack: tienda-dev
test: ["./bin/test"]
migrations: true
```

El archivo acepta un documento YAML de hasta 16 KiB. Usá el nombre de imagen completo sin esquema, etiqueta ni digest. La ruta debe coincidir con la del repositorio. La prueba es obligatoria. Cada elemento de la lista es un argumento y el primero es el ejecutable dentro de la imagen. La prueba y la migración reemplazan el entrypoint. Los scripts deben estar en la imagen y ser ejecutables por su usuario.

## 2. Política central y servicio de destino

El operador guarda la [política](../examples/deploy/policy.yml) fuera de los repositorios de aplicaciones. Cada regla reserva un stack para un solo repositorio.

```yaml
rules:
  - scope: empresa/saas/*
    repository: empresa/saas/tienda
    branch: dev
    environment: dev
    image: imagenes.ejemplo.com/empresa/saas/tienda
    stack: tienda-dev
    service: web
    migration: ["./bin/migrate", "up"]
    network: tienda-dev_backend
    env_secret: true
```

- `scope` admite la ruta exacta o una ruta de grupo o proyecto terminada en `/*` para descendientes. `repository` vincula el destino con una ruta exacta dentro de ese alcance. Agregá una regla por destino. Dos repositorios hermanos no pueden reclamar el mismo stack.
- El ejemplo actualiza `tienda-dev_web`. En la definición del servicio del stack de destino, agregá estas etiquetas bajo `deploy.labels`. El deployer también verifica la etiqueta de namespace del stack.
- Para omitir migraciones eliminá `migration`, `network` y `env_secret` de la regla y usá `migrations: false` en el manifiesto. Un repositorio no puede desactivar una migración requerida por la política.

```yaml
services:
  web:
    deploy:
      labels:
        sdv.environment: dev
        sdv.repository: empresa/saas/tienda
networks:
  backend:
    driver: overlay
    attachable: true
```

La red para migraciones debe ser una overlay adjuntable del stack con prefijo `<stack>_`. Usá credenciales limitadas a la base de desarrollo. Con `env_secret: true`, montá en el deployer un secreto llamado `<stack>-env` en formato `CLAVE=valor` para `docker run --env-file`. El [override de ejemplo](../examples/deploy/migrations.yml) lo vincula con un Docker Secret externo. Esas variables quedan disponibles para el código de migración y para quien pueda inspeccionar el contenedor. No uses secretos de producción.

### Aprobación automática opcional en dev

En la regla central del repositorio, junto a `environment: dev`, agregá **`auto_approve: true`**. Si se omite o vale `false`, la aprobación sigue siendo manual. No agregues la opción al manifiesto del repositorio. El entorno de producción sigue bloqueado.

Esto autoriza automáticamente todas las ejecuciones válidas de esa regla, incluidas fusiones, reintentos y ejecuciones manuales en la revisión vigente. Otorgá escritura en esa rama únicamente a quienes puedan desplegar en dev. SDV exige que el builder termine la publicación con un digest válido, comprueba la revisión y la política y registra `policy:auto_approve` como aprobador. Si cambia la opción durante un pipeline, generá una nueva ejecución. Una aprobación pendiente no se convierte retroactivamente en automática.

**Para conservar los workers instalados**, dejá intactos su imagen, `SDV_POLICY_FILE` y `SDV_POLICY_NAME`. Las versiones anteriores rechazan claves YAML desconocidas. Copiá el archivo de política completo, agregá la opción solo en la copia para SDV y configurá estas variables en el manager.

```dotenv
SDV_APP_POLICY_FILE=./.secrets/deploy-policy-app.yml
SDV_APP_POLICY_NAME=sdv_app_policy_v1
```

Actualizá la imagen de la app y usá el script `./swarm` actualizado. El archivo [app-policy.yml](../app-policy.yml) monta la copia únicamente en SDV. Las reglas de destino y migración deben coincidir en ambos archivos. Incrementá `SDV_APP_POLICY_NAME` al editar la copia. Con todos los componentes en esta versión, también podés usar una sola política compartida.

## 3. Imágenes, nodos y secretos

Usá un entorno de desarrollo aislado. **El socket Docker le da a cada worker control sobre su daemon**. Separá el builder del runner, del manager y del almacenamiento de SDV. El deployer requiere un manager del Swarm de desarrollo. Las validaciones de la aplicación no reducen los privilegios del socket del manager. No montes un manager compartido con producción en este worker. Revisá el código antes de autorizar un repo y los cambios antes de aprobar una versión.

En el equipo de construcción, compilá las dos imágenes del mismo commit. El worker reutiliza el binario de SDV y agrega el CLI Docker. Publicá ambas imágenes en un registry accesible para el clúster.

```sh
export SDV_IMAGE=registry.ejemplo.com/infra/sdv:0.2
export SDV_WORKER_IMAGE=registry.ejemplo.com/infra/sdv-worker:0.2
docker build -t "$SDV_IMAGE" .
docker build -f Dockerfile.worker --build-arg SDV_IMAGE="$SDV_IMAGE" -t "$SDV_WORKER_IMAGE" .
docker push "$SDV_IMAGE"
docker push "$SDV_WORKER_IMAGE"
```

En el manager, además de los secretos y etiquetas del [stack base](despliegue.md), creá los siguientes recursos una sola vez. Sustituí los nombres de nodo y las rutas privadas.

```sh
docker node update --label-add sdv_builder=true nodo-builder
docker node update --label-add sdv_deployer_dev=true manager-dev
openssl rand -hex 32 | docker secret create sdv_builder_token -
openssl rand -hex 32 | docker secret create sdv_deployer_dev_token -
docker secret create sdv_builder_registry /ruta/privada/builder/config.json
docker secret create sdv_deployer_registry /ruta/privada/deployer/config.json
docker secret create tienda_dev_migration_env /ruta/privada/tienda-dev.env
```

Los dos archivos `config.json` son configuraciones Docker independientes con autenticación para el registry, sin dependencias de gestores de credenciales del escritorio. Usá una cuenta de publicación para el builder y una de lectura para el deployer. Si usás el registro de SDV, asigná permisos de escritura y lectura respectivamente sobre los repositorios correspondientes. No reutilices los tokens de transporte de los workers como credenciales Docker. El último secreto solo hace falta si la regla lo solicita.

## 4. Activar en Swarm

En el manager agregá al `.env` de SDV las rutas y las imágenes reales. Conservá la configuración de MySQL y el dominio público HTTPS. El proxy debe reenviar POST a `/workers/v1/` preservando Authorization y permitir descargar el archivo de código. Limitá esa ruta a las redes de los workers.

```dotenv
SDV_IMAGE=registry.ejemplo.com/infra/sdv:0.2
SDV_WORKER_IMAGE=registry.ejemplo.com/infra/sdv-worker:0.2
SDV_POLICY_FILE=./.secrets/deploy-policy.yml
SDV_POLICY_NAME=sdv_deploy_policy_v1
SDV_WORKERS_OVERRIDE=./.secrets/migrations.yml
```

```sh
./swarm config
./swarm deploy
docker stack ps sdvlite
```

El script agrega [workers.yml](../workers.yml) cuando definís `SDV_POLICY_FILE`. El override es opcional. Revisá que el nuevo stack incluya las tres credenciales de transporte en app y solo la de cada rol en su worker. Para cambiar la política incrementá `SDV_POLICY_NAME` porque las configs de Swarm son inmutables. Para deshabilitar los workers, detenelos, quitá ambas rutas del entorno y volvé a desplegar el stack base. Retirá los servicios sobrantes manualmente si Swarm los conserva.

## Operación y recuperación

- Los workers consultan la cola cada cinco segundos. Las pruebas y migraciones tienen límites de memoria, CPU y procesos. El build usa el daemon del nodo dedicado y sus propios recursos. Los límites del contenedor del worker no limitan el build. Revisá [las variables](../.env.example).
- Los resultados guardan la etapa, el digest y la decisión de aprobación. No se vuelca la salida de las migraciones con posibles credenciales. Consultá `docker service logs sdvlite_builder` y `docker service logs sdvlite_deployer-dev` para diagnosticar una etapa.
- Cada ejecución tiene hasta 30 minutos en el worker. Un fallo de migración impide actualizar el servicio. No se revierten cambios de base de datos automáticamente. Usá migraciones idempotentes y compatibles con la versión que sigue sirviendo tráfico.
- Solo puede haber un despliegue activo por stack. Si un worker desaparece después de tomar el trabajo, la cola conserva el estado y no repite la migración. Antes de liberar una ejecución huérfana, detené el worker afectado, verificá que no siga corriendo el contenedor `sdv-deployer-dev-<id>` o `sdv-builder-<id>` y comprobá el estado real de la base y el servicio. Un operador de MySQL puede entonces marcar exclusivamente ese trabajo como fallido y liberar el bloqueo. Reemplazá el ID de ejemplo y revisá la fila antes de confirmar.

```sql
SET @job_id = 123;
SELECT j.id,j.path,j.rev,j.state,d.stack,d.digest FROM jobs j JOIN deployments d ON d.job=j.id WHERE j.id=@job_id;
UPDATE jobs j JOIN deployments d ON d.job=j.id
SET j.state='error',d.lease='',d.busy_stack=NULL
WHERE j.id=@job_id AND j.state IN ('construyendo','desplegando');
```

Reiniciá el worker y generá un pipeline nuevo si corresponde. Cada ejecución vuelve a evaluar la política de aprobación.
