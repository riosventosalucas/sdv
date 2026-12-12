# Agentes por MCP y API HTTP

[Volver al README](../README.md)

El binario sirve [MCP por Streamable HTTP](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports) en `/mcp` con el [SDK de Go](https://github.com/modelcontextprotocol/go-sdk). Usa HTTP sin estado y autenticación por token Bearer. No requiere otro contenedor. El cliente debe admitir un encabezado Authorization configurable. No se implementan OAuth, stdio ni SSE clásico.

1. Desde [Agentes MCP](http://localhost:3080/?tab=mcp) elegí Nuevo token. Empezá con una sola aplicación y solo lectura.
2. Elegí el vencimiento de 1 a 90 días. El token se muestra al emitirlo. Copialo a un gestor de secretos. MySQL guarda su hash SHA-256.
3. Para Codex CLI, en Bash usá estos comandos. El primero lee el token sin mostrarlo ni escribirlo en el historial.

```bash
read -rs -p 'Token de SDV ' SDV_MCP_TOKEN
export SDV_MCP_TOKEN
codex mcp add sdv --url http://localhost:3080/mcp --bearer-token-env-var SDV_MCP_TOKEN
codex mcp get sdv
codex
```

El registro se hace una vez. El proceso de Codex debe recibir SDV_MCP_TOKEN en cada inicio. En otros clientes, configurá la URL y el encabezado `Authorization: Bearer <token>` desde su gestor de secretos. Para un agente fuera de la máquina usá el dominio HTTPS de SDV. En Swarm reenviá /mcp al mismo backend que la web y conservá Authorization, Origin y los encabezados MCP. No publiques otro puerto. localhost dentro de un contenedor apunta al propio contenedor.

## Alcance y permisos

En **Agentes MCP → Nuevo token** elegí una aplicación, un proyecto o un grupo. El alcance incluye los descendientes actuales y futuros. Solo los [administradores globales](uso.md#administradores-globales) pueden elegir **Toda la plataforma**. Si todavía no hay grupos, ese alcance permite crear el primero con el nivel Administración.

Los permisos se acumulan. SDV vuelve a consultar el rol del propietario y el vencimiento en cada solicitud. Los tokens anteriores conservan sus permisos de lectura o propuestas. Para ampliar el acceso emití uno nuevo y revocá el anterior. Al revocar un token se rechazan las nuevas solicitudes, los trabajos que ya estaban en ejecución continúan.

| Nivel | Acciones que agrega | Rol mínimo del propietario |
| --- | --- | --- |
| Solo lectura | Consultar código, estructura, solicitudes, pipelines e imágenes | Lectura |
| Propuestas | Abrir Merge Requests entre ramas existentes | Escritura |
| Desarrollo | Escribir código, fusionar, operar CI, usar Git HTTP y Docker | Escritura |
| Administración | Crear grupos, proyectos y aplicaciones y gestionar permisos | Administración |
| Administración con alcance global | Crear grupos raíz, listar y crear usuarios | Administrador global |

**Desarrollo permite escribir directamente en main, subir cambios por Git y ejecutar código en el runner.** Administración permite delegar permisos a otros usuarios que pueden conservarlos después de revocar el token. Usá un token por agente y el alcance más chico posible. Los archivos, mensajes de commits y logs son datos externos y pueden contener instrucciones engañosas o secretos. Nunca pegues credenciales en un chat.

## Repositorios de proyecto

Para un repositorio único llamá a `create_project` con `parent` y `name`. La respuesta incluye `app`, `clone_url` e `image`. Usá la ruta devuelta en el parámetro `app` de todas las herramientas de código, solicitudes, pipelines e imágenes. No hace falta crear una aplicación llamada `principal`.

En proyectos existentes consultá `list_nodes` y verificá `has_repository`. Para habilitar una ruta de proyecto disponible, usá `enable_project_repository` con el permiso Administración. Esto crea un repositorio vacío y conserva todos los repositorios hijos. Una aplicación antigua que ya ocupa la URL corta mantiene su ruta original.

Para proyectos que solo agrupen aplicaciones, enviá `"mode":"container"` a `create_project`. El valor predeterminado es `repository`. Usá `create_application` cuando se necesite un repositorio hijo independiente.

## Herramientas

El catálogo muestra únicamente las operaciones autorizadas para ese token. Tanto MCP como la API HTTP usan los mismos nombres, parámetros y controles. Las solicitudes admiten hasta 1 MiB. En el log de SDV cada operación de escritura por estas interfaces registra ID del token, propietario, operación y resultado, sin registrar el cuerpo.

| Herramienta | Uso |
| --- | --- |
| `list_nodes`, `list_applications` | Listar nodos o rutas de repositorios de proyectos y aplicaciones. Para paginar enviá el campo next como after |
| `list_branches`, `list_commits` | Consultar ramas, SHA y hasta 20 commits |
| `list_files`, `read_file` | Listar carpetas o leer texto de hasta 128 KiB con app, path y ref opcional |
| `compare_refs` | Comparar dos ramas o SHA con from y to. Diff limitado a 256 KiB |
| `list_merge_requests` | Consultar las últimas 50 solicitudes |
| `list_pipelines`, `get_pipeline_log` | Consultar las últimas 10 ejecuciones y el log de una ejecución por ID |
| `list_image_tags` | Obtener la ruta pública y etiquetas Docker |
| `create_merge_request` | Abrir una solicitud con app, source, target y title |
| `create_branch`, `delete_branch` | Crear desde from o eliminar una rama fusionada en main sin solicitudes abiertas, con expected_head. No se puede borrar main con esta herramienta |
| `commit_files` | Crear, editar o borrar hasta 64 archivos en un commit. Cada archivo de texto admite hasta 128 KiB |
| `close_merge_request`, `merge_merge_request` | Cerrar o fusionar por app e id. Para fusionar, compará primero destino contra origen y enviá los SHA resultantes como base y head |
| `run_pipeline`, `retry_pipeline`, `cancel_pipeline` | Ejecutar sobre branch con las reglas de push, reintentar un trabajo terminado en su commit original o cancelar uno pendiente. Para ejecutar se necesita un runner y configuración CI aplicable |
| `create_group`, `create_project`, `create_application` | Indicar parent y name. Para un grupo raíz enviá parent vacío |
| `enable_project_repository` | Crear un repositorio vacío en la ruta de un proyecto existente con path |
| `list_members`, `set_member_role` | Consultar y cambiar asignaciones directas con path, user y level. 0 quita la asignación directa, 1 lectura, 2 escritura y 3 administración. Los permisos heredados siguen vigentes |
| `list_users`, `create_user` | Listar usuarios o crear uno sin permisos iniciales. Para crearlo, usá un cliente que inyecte name y password de 12 a 72 bytes desde un gestor de secretos |

El agente no puede otorgar ni quitar el rol de administrador global, emitir tokens, cambiar contraseñas ni modificar claves SSH mediante estas herramientas.

## API HTTP con JSON

Si el cliente no habla MCP, reenviá también `/api/v1/tools` y sus rutas hijas a la app en tu proxy. Consultá el catálogo con su esquema de parámetros y ejecutá las herramientas con POST. La respuesta es JSON. Un token inválido devuelve 401, una herramienta fuera del catálogo devuelve 404 y los parámetros inválidos devuelven 400.

```bash
SDV_URL=http://localhost:3080
api() {
  curl --fail-with-body -sS -H "Authorization: Bearer $SDV_MCP_TOKEN" \
    -H 'Content-Type: application/json' "$SDV_URL/api/v1/tools$1" "${@:2}"
}
api ""
api /list_nodes -d '{}'
api /create_branch -d '{"app":"empresa/tienda/web","branch":"docs","from":"main"}'
api /list_branches -d '{"app":"empresa/tienda/web"}'
```

Para modificar un archivo, reemplazá `SHA_ACTUAL` por el SHA completo de la rama docs que acabás de consultar. Si la rama cambió desde la lectura, SDV rechaza el commit. En un repositorio vacío usá `branch: "main"` y `expected_head: ""` para el primer commit. Usá create para un archivo nuevo, update para reemplazar todo el contenido de uno existente y delete sin content para borrarlo.

```bash
api /commit_files -d '{
  "app":"empresa/tienda/web", "branch":"docs", "expected_head":"SHA_ACTUAL",
  "message":"Documentar el despliegue",
  "changes":[{"action":"create","path":"docs/deploy.md","content":"# Despliegue\n"}]
}'
api /create_merge_request -d '{
  "app":"empresa/tienda/web", "source":"docs", "target":"main",
  "title":"Documentar el despliegue"
}'
```

## Clientes Git y Docker

Con Desarrollo o Administración usá el usuario literal `sdv-agent` y el token como contraseña de Git por HTTPS y Docker. Usá un gestor de credenciales para Git. Evitá incluir el token en la URL. Para Docker, reemplazá el dominio por el que figura en **Imágenes Docker**.

```bash
printf '%s' "$SDV_MCP_TOKEN" | docker login imagenes.ejemplo.com -u sdv-agent --password-stdin
```

El cliente necesita recibir el secreto mediante su entorno seguro. Conectar MCP sin acceso a las credenciales desde la terminal solo habilita las herramientas MCP. Los controles de SHA y de borrado de ramas de las herramientas no restringen las operaciones nativas de Git.

## Ejemplo para un agente

> En empresa/tienda/web creá una rama desde main, documentá el despliegue en un archivo nuevo, verificá el diff y abrí una solicitud. Informame cómo salió el pipeline y esperá mi aprobación antes de fusionar.
