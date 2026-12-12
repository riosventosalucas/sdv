# Usar el mismo lector de .env que Compose, sin ejecutar el contenido.
if [ -f .env ]; then
  settings=$(docker compose config --environment) || exit 1
  while IFS= read -r entry; do
    case "${entry%%=*}" in
      SDV_*|MYSQL_*|REGISTRY_URL|REGISTRY_PUBLIC_URL|PUBLIC_URL|CI_*|GOMEMLIMIT|GOMAXPROCS|COMPOSE_PROFILES)
        export "$entry" ;;
    esac
  done <<END
$settings
END
  unset settings entry
fi
