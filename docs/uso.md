# Guía de uso

[Volver al README](../README.md)

## Navegación rápida

En **Inicio** podés entrar al código, copiar la URL de Git y marcar repositorios con la estrella. Los favoritos y el estado de la barra lateral se guardan por usuario en el navegador. Desde **Nuevo** podés elegir el grupo o proyecto de destino según tus permisos.

Abrí la búsqueda con **Ctrl K**, **⌘ K** o **/**. Escribí parte de la ruta, elegí el resultado con las flechas y presioná **Enter**. Dentro del repositorio podés filtrar los archivos de la carpeta actual.

En el repositorio, **Código** permite copiar los comandos de clonación por HTTP(S) o SSH. El mensaje y la fecha de cada fila abren el diff del último cambio encontrado en la rama. En pantallas chicas tocá la fecha. Si la búsqueda en el historial supera los 750 ms o 4 MiB, las filas pendientes muestran un guion.

**Pipelines** y **Merge requests** en la barra lateral muestran hasta 50 registros recientes de los repositorios a los que tenés acceso. Seleccioná un registro para abrir el detalle en su repositorio.

## Grupos, proyectos y aplicaciones

Creá grupos desde Inicio. Entrá a un grupo para crear un subgrupo o proyecto. En **Nuevo proyecto** se selecciona **Con repositorio Git propio** por defecto. Por ejemplo, el proyecto `empresa/desarrollo/portal` se clona como `empresa/desarrollo/portal.git`. Ya podés subir código ahí.

Si el proyecto debe reunir varios repositorios separados, podés elegir **Solo agrupar aplicaciones**. En ambos tipos de proyecto podés crear aplicaciones desde la pestaña **Aplicaciones**. Cada una tiene su propio repositorio, pipelines e imágenes Docker.

Para darle un repositorio propio a un proyecto que solo agrupa aplicaciones, abrilo con permisos de administración y confirmá **Activar repositorio Git**. La nueva ruta apunta a un repositorio vacío. Si ya tenías una aplicación llamada `principal`, su historial, permisos e imágenes quedan en su ubicación anterior. Si una aplicación antigua ya ocupa la ruta Git corta, SDV conserva esa ruta y evita crear un repositorio encima. Los permisos se heredan desde los grupos y proyectos hacia las aplicaciones.

Los nombres aceptan minúsculas ASCII, números y guiones, hasta 48 caracteres por nombre y 512 por ruta. La raíz v2 está reservada. Desde Miembros podés otorgar lectura, escritura o administración. Se aplica el máximo entre permisos directos y heredados. Quitar un rol directo no revoca el heredado.

```sh
git clone http://localhost:3080/empresa/desarrollo/tienda/web.git
cd web
printf '%s\n' 'echo "Pipeline correcto"' > .sdv.sh
git add .sdv.sh
git commit -m "Agregar prueba"
git push origin main
```

El ejemplo asume que ya creaste la aplicación y habilitaste el perfil `ci`. Si el repositorio está vacío, asegurate de que el primer commit quede en la rama `main`.

## Administradores globales

Desde **Usuarios** en la barra lateral, un administrador global puede crear cuentas y elegir **Hacer administrador** junto al nombre de otro usuario. Confirmá el cambio en el diálogo. El nuevo administrador puede gestionar cuentas y accesos, crear grupos raíz, administrar todos los repositorios actuales y futuros y emitir tokens para toda la plataforma.

Para limitar el acceso a un grupo, proyecto o aplicación, usá **Miembros** dentro de ese espacio. Ese permiso de administración solo se extiende a sus descendientes.

**Quitar administración** retira el rol global y revoca los tokens de alcance global. Los permisos directos y heredados se conservan. Los cambios se aplican a partir de la siguiente solicitud. Los tokens revocados siguen sin funcionar aunque se restituya el rol. La cuenta inicial `admin` está protegida y nadie puede cambiar su propio rol global. La asignación de este rol se realiza desde la web.

## Interfaz

La barra lateral permite navegar por tipo o por árbol. Usá Ctrl K (⌘ K en Mac) para buscar por ruta. La pestaña Aplicaciones muestra la última ejecución de cada aplicación. Los proyectos con repositorio propio muestran sus propias ejecuciones en Pipelines. En Miembros se gestionan los accesos directos y se ven los heredados. El menú de cuenta permite cambiar la contraseña.

La vista de repositorio muestra la rama seleccionada, los últimos 20 commits y archivos de texto de hasta 128 KiB. El navegador no modifica el código. La aplicación sirve los estilos y scripts desde el binario de Go. Al modificar ui.css, ui.js o ui.html, reconstruí la imagen con `docker compose up -d --build app`.

## Ramas y revisión de código

El selector cambia la rama de Repositorio y Commits. La lista de archivos muestra el README.md formateado si existe. Al abrir un Markdown se ven tanto la vista previa como el código. El HTML embebido está deshabilitado.

En Comparar se aceptan ramas o identificadores de commits alcanzables desde ramas locales. Un clic en un commit lo compara con su primer padre. Los diffs se limitan a 256 KiB. Merge Requests permite abrir una solicitud entre ramas de la misma aplicación, revisar cambios desde el ancestro común, cerrar y fusionar. Hace falta escritura para estas acciones. Al fusionar se genera un commit con dos padres y se conserva la rama origen. Si las referencias cambiaron, revisá la versión nueva. Resolvé los conflictos localmente. No hay aprobaciones obligatorias ni protección de ramas.

## SSH de lectura

En el menú de cuenta, abrí Claves SSH y pegá tu clave pública OpenSSH (.pub). Evitá compartir la privada. El botón SSH de cada app copia el comando de clonación. Ejemplo local

```sh
git clone ssh://git@localhost:2223/empresa/desarrollo/tienda/web.git
```

El usuario SSH es git. Cada clave identifica a una cuenta y se verifican permisos de lectura sobre el repositorio. Se admiten clone y fetch. Para subir cambios configurá HTTP(S) como URL de escritura. En Swarm el puerto 2223 usa TCP directo, separado de HTTPS. Habilitalo únicamente desde las redes autorizadas y asegurá que el dominio resuelva al clúster. Conservá /repos/.sdv_host_key en el respaldo privado del volumen. Al eliminar una clave se revocan las conexiones nuevas.

## Registro de imágenes

Para el registro incluido activá el perfil `images`. Si configuraste [un dominio propio](despliegue.md#registro-de-imágenes-con-dominio-propio), reemplazá `localhost:3080` por la dirección que aparece en **Imágenes Docker**. Para el ejemplo necesitás una imagen local llamada `mi-imagen:local` y acceso de escritura sobre la aplicación.

El registro admite una imagen con múltiples etiquetas por ruta de repositorio. Para publicar desde tu equipo usá tu usuario y contraseña de SDV.

```sh
docker login localhost:3080 -u admin
docker tag mi-imagen:local localhost:3080/empresa/desarrollo/tienda/web:v1
docker push localhost:3080/empresa/desarrollo/tienda/web:v1
docker pull localhost:3080/empresa/desarrollo/tienda/web:v1
docker logout localhost:3080
```

## Prueba de integración

Ejecutá esta prueba únicamente sobre un entorno descartable, antes de cambiar la contraseña inicial del administrador.

```sh
./start --profile ci --profile images
./verify
```

En una instalación local de prueba con la contraseña inicial, `./verify` crea un grupo y lector aleatorios, prueba Git, verifica rechazos de escritura y lectura fuera del grupo, ejecuta un pipeline y publica Alpine en el registro. Deja esos datos en la instancia. Requiere Bash, Git, curl, Docker y OpenSSL.

Los rechazos 403 al intentar escribir con solo lectura y 404 al consultar otra aplicación son resultados esperados. Buscá el mensaje final de éxito y verificá que el comando termine con código cero.
