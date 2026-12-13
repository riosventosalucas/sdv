# Pipelines y compatibilidad con GitLab CI

[Volver al README](../README.md) · [Construcción y despliegue aprobados](workers.md)

SDV interpreta un subconjunto de la [sintaxis de GitLab CI](https://docs.gitlab.com/ci/yaml/) con su runner propio. Al actualizar, recreá también el runner para cargar el nuevo protocolo. Ejecutá el siguiente comando desde la raíz con el entorno MySQL correspondiente.

```sh
docker compose --profile ci up -d --build --force-recreate app runner
```

Un push a una rama o una fusión con .gitlab-ci.yml en la raíz tiene prioridad sobre .sdv.sh. Sin YAML se mantiene .sdv.sh en main. Este ejemplo comprueba la existencia de una portada HTML.

```yaml
default:
  image: alpine:3.23
stages: [build, test]
variables:
  SITIO: public
estructura:
  stage: build
  script:
    - test -s "$SITIO/index.html"
prueba:
  stage: test
  rules:
    - if: '$CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH'
  script:
    - grep -q '<title>' public/index.html
```

- Se admiten etapas, trabajos, image como cadena, variables literales, before_script, script y after_script. Se reconocen only/except con nombres de rama, branches o pushes. Las rules por trabajo admiten if simple con CI_COMMIT_BRANCH, CI_COMMIT_REF_NAME, CI_DEFAULT_BRANCH o CI_PIPELINE_SOURCE, igualdad o desigualdad con texto entre comillas o con $CI_DEFAULT_BRANCH o $CI_COMMIT_BRANCH y when never/on_success. La rama predeterminada es main.
- CI_IMAGES admite una lista separada por comas de imágenes adicionales de confianza que tengan /bin/sh y tar. Alpine 3.23 está habilitada siempre. Los trabajos corren en serie en contenedores nuevos sin red y sin estado compartido. Se detiene la ejecución ante el primer fallo. El resultado y los logs se agrupan por pipeline. Máximo 32 trabajos y 60 000 bytes de YAML.
- No hay API de GitLab Runner, eventos de tags o de solicitudes, paralelismo, include, extends, needs, artifacts, cache, services ni despliegues manuales. Las directivas desconocidas generan un error de configuración. No guardes secretos en el archivo. Los logs no enmascaran valores.

## Ejecución y aislamiento

Un cambio en main con .sdv.sh crea un trabajo. El runner procesa uno a la vez en Alpine 3.23 sin red, sin socket Docker dentro del trabajo y con 128 MiB de memoria, medio núcleo y cinco minutos. Usá scripts pequeños y confiables. Los archivos de la aplicación descomprimidos y temporales deben caber en 64 MiB. El resultado se consulta al recargar la página. El runner sí controla el daemon Docker de su host. Dedicá un worker a CI y evitá ejecutar código de terceros.
