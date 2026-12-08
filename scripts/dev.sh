#!/usr/bin/env sh
set -eu

db=${ALAUDA_STORAGE_PROVIDER:-sqlite}
reset_password=0
http_port= tls_mode= tls_hosts= tls_cert= tls_key= agent_core_url=
enable_agents=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --db|--database)
      [ "$#" -ge 2 ] || { echo "Missing value for $1. Supported values: postgres, sqlite." >&2; exit 2; }
      db=$2
      shift 2
      ;;
    --reset-dev-password)
      reset_password=1
      shift
      ;;
    --http-port|--tls-mode|--tls-hosts|--tls-cert|--tls-key|--agent-core-url)
      [ "$#" -ge 2 ] && [ -n "$2" ] || { echo "Missing value for $1." >&2; exit 2; }
      case "$1" in
        --http-port) http_port=$2 ;;
        --tls-mode) tls_mode=$2 ;;
        --tls-hosts) tls_hosts=$2 ;;
        --tls-cert) tls_cert=$2 ;;
        --tls-key) tls_key=$2 ;;
        --agent-core-url) agent_core_url=$2 ;;
      esac
      shift 2
      ;;
    --enable-agents)
      enable_agents=1
      shift
      ;;
    *) echo "Unknown argument: $1" >&2; exit 2 ;;
  esac
done

db=$(printf "%s" "$db" | tr "[:upper:]" "[:lower:]")
if [ "$db" = postgresql ]; then db=postgres; fi
case "$db" in
  postgres|sqlite) ;;
  *) printf "Unsupported database provider '%s'. Supported values: postgres, sqlite\n" "$db" >&2; exit 2 ;;
esac

set -- -NoProfile -File "$(dirname "$0")/run-app.ps1" -DatabaseProvider "$db"
if [ "$reset_password" -eq 1 ]; then set -- "$@" -ResetDevPassword; fi
if [ -n "$http_port" ]; then set -- "$@" -HttpPort "$http_port"; fi
if [ -n "$tls_mode" ]; then set -- "$@" -TlsMode "$tls_mode"; fi
if [ -n "$tls_hosts" ]; then set -- "$@" -TlsHosts "$tls_hosts"; fi
if [ -n "$tls_cert" ]; then set -- "$@" -TlsCert "$tls_cert"; fi
if [ -n "$tls_key" ]; then set -- "$@" -TlsKey "$tls_key"; fi
if [ "$enable_agents" -eq 1 ]; then set -- "$@" -EnableAgents; fi
if [ -n "$agent_core_url" ]; then set -- "$@" -AgentCoreUrl "$agent_core_url"; fi

if command -v pwsh >/dev/null 2>&1; then exec pwsh "$@"; fi
if command -v powershell.exe >/dev/null 2>&1; then exec powershell.exe -ExecutionPolicy Bypass "$@"; fi
echo "PowerShell is required to run the existing development bootstrap workflow." >&2
exit 1
