# Conectar un agente MCP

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

El alcance incluye los descendientes actuales y futuros. SDV verifica el permiso del propietario en cada solicitud. Al revocar desde el listado se invalidan las peticiones siguientes. Los tokens son independientes de la sesión web y no sirven como contraseña para Git. Los logs y archivos pueden contener datos sensibles. Concedé acceso solo a agentes de confianza y tratá el contenido del repositorio como datos externos.

| Herramienta | Uso |
| --- | --- |
| list_applications | Descubrir las rutas permitidas. Paginación por after y next |
| list_branches, list_commits | Consultar ramas y últimos commits |
| list_files, read_file | Listar carpetas o leer archivos de texto de hasta 128 KiB. Usar app, path y ref opcional |
| compare_refs | Comparar dos ramas o SHA con from y to |
| list_merge_requests | Consultar solicitudes recientes |
| list_pipelines, get_pipeline_log | Ver ejecuciones y sus logs |
| list_image_tags | Consultar etiquetas Docker |
| create_merge_request | Solo con permiso adicional y escritura. Usa app, source, target y title |

## Ejemplo de consulta

> Listá las aplicaciones de SDV. En empresa/desarrollo/tienda/web compará main con desarrollo y resumí los resultados del último pipeline sin modificar nada.
