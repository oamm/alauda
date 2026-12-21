#!/usr/bin/env python3
"""Exercise the production image's CLI against disposable Docker resources.

Only bootstrap/password rotation and operations absent from the CLI use HTTP.
No production configuration, accounts, databases or Docker resources are reused.
"""
import argparse
import hashlib
import base64
import json
import os
from pathlib import Path
import runpy
import secrets
import socket
import ssl
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
import urllib.parse
import uuid


def docker(*args, env=None, expected=0, operation=None):
    run = subprocess.run(["docker", *args], capture_output=True, text=True,
                         env=env, timeout=150)
    if run.returncode != expected:
        # Docker/configuration errors can include credentials. Never echo them.
        raise RuntimeError(f"{operation or 'Docker ' + args[0]} failed: exit {run.returncode}, expected {expected}")
    return run.stdout.strip()


def wait_for(test, label, seconds=90):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        if test():
            return
        time.sleep(0.2)  # bounded readiness polling, not a startup delay
    raise RuntimeError(f"Readiness deadline exceeded: {label}")


def ready(container):
    run = subprocess.run(["docker", "exec", container, "registry", "probe"],
                         capture_output=True, timeout=12)
    return run.returncode == 0


def seed_secret_bindings(api, environment, address):
    settings = "/api/v1/settings"
    references = [
        api(settings + "/secret-references", {
            "name": "Migration " + alias, "source": "Local", "value": secrets.token_urlsafe(24),
            "environmentId": environment, "enabled": True,
        })
        for alias in ("password", "username")
    ]
    group = api(settings + "/secret-groups", {
        "name": "Migration credential group", "environmentId": environment, "enabled": True,
        "references": [{"id": ref["id"], "alias": alias}
                       for ref, alias in zip(references, ("password", "username"))],
    })
    for grouped in (True, False):
        check = api("/registry.v1.HealthService/CreateHealthCheck", {
            "name": "Grouped migration fixture" if grouped else "Individual migration fixture",
            "type": "HEALTH_CHECK_TYPE_REDIS", "enabled": False, "intervalSeconds": 30, "timeoutSeconds": 3,
            "directTarget": {"environmentId": environment, "address": address, "port": 6379},
            "metadata": {"authenticationMode": "ExternalSecretProvider", "tlsMode": "verify-full"},
        })["healthCheck"]
        path = settings + "/secret-bindings/" + check["id"]
        state = api(path)
        mapping = {key: state[key] for key in ("configurationRevision", "checkUpdatedAt")}
        for ref, field in zip(references, ("credential", "username")):
            group_id = group["id"] if grouped else ""
            choice = next(item for item in state["choices"] if item["id"] == ref["id"]
                          and item["role"] == field and item.get("groupId", "") == group_id)
            mapping[field + "Id"] = ref["id"]
            mapping[field + "Revision"] = choice["revision"]
        if grouped:
            mapping.update(groupId=group["id"], usernameGroupId=group["id"])
        api(path, mapping, method="PUT")


def migration_probe(query, source_version, target_tag, migration):
    updater = runpy.run_path(str(Path(__file__).with_name("update-production.py")))
    journal_sql = updater["SCHEMA"]
    journal, checks = updater["preservation_plan"](source_version, target_tag, query(journal_sql))
    fingerprints = updater["snapshot"](query, checks, 0)
    label = f"migration {migration}" if migration else "HTTP source policy upgrade"
    context = f"Distribution fixture for {label}"

    def verify():
        check_snapshot = updater["verify_snapshot"]
        check_snapshot(query, journal, checks, fingerprints, context)

        def reject(sql, expected):
            def altered(statement):
                data = query(statement)
                return data + b"unexpected fixture row\n" if statement == sql else data

            try:
                check_snapshot(altered, journal, checks, fingerprints, context)
            except RuntimeError as error:
                assert str(error).endswith(expected)
            else:
                raise AssertionError(f"Verification of {label} accepted altered data")

        reject(journal_sql, "unexpected migration journal")
        for name, _, destination in checks:
            if name in ("secret group mappings", "credential bindings", "Agent identities and assignments",
                        "Agent identities, assignments and hostname pins", "Agent identities and hostname pins",
                        "Agent environment grants", "Health Check targets", "Agent jobs and evidence",
                        "Agent monitor assignments and due times", "Agent snapshots", "Agent authorization grants",
                        "network rule documents", "Agent monitor acknowledgments",
                        "HTTP source policy", "instance memberships and unassigned primaries",
                        "instance memberships and primary assignments", "instance registrations", "endpoint registrations",
                        "event stream positions"):
                reject(destination, "did not preserve " + name)
        print(f"PASS {label} preservation and mismatch checks (PostgreSQL/HTTPS).", flush=True)

    return verify


def exercise(image, database, transport, previous_image):
    prefix = "alauda-smoke-" + uuid.uuid4().hex[:12]
    core, redis, pg = prefix + "-core", prefix + "-redis", prefix + "-pg"
    containers, volumes, tunnels = [], [], {}
    token = ""
    with tempfile.TemporaryDirectory(prefix=prefix) as temp:
        root = Path(temp)
        try:
            # Dedicated bridge; the API port is published on host loopback only.
            # Docker's internal gateway mode suppresses published ports on some engines.
            docker("network", "create", prefix)
            docker("volume", "create", prefix)
            volumes.append(prefix)
            # The CLI uses the same server authentication and TLS trust as API clients.
            docker("run", "-d", "--name", redis, "--network", prefix, "redis:7-alpine")
            containers.append(redis)
            redis_ip = docker("inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", redis)
            migration = ""
            http_policy_upgrade = False
            if previous_image and database == "postgres" and transport == "https":
                source_version = docker("run", "--rm", "--network", "none", "--entrypoint", "registry",
                                        previous_image, "version")
                target_version = docker("run", "--rm", "--network", "none", "--entrypoint", "registry",
                                        image, "version")
                target_tag = "v" + target_version.split()[2].split("+", 1)[0].split("-dev", 1)[0]
                if source_version.startswith("registry version 0.18.4 ") and target_tag in ("v0.18.5", "v0.18.6"):
                    migration = "052"
                elif source_version.startswith("registry version 0.18.6 ") and target_tag == "v0.18.7":
                    migration = "053"
                elif source_version.startswith("registry version 0.18.8 ") and target_tag == "v0.18.9":
                    migration = "055"
                elif source_version.startswith("registry version 0.18.9 ") and target_tag == "v0.18.10":
                    migration = "057"
                elif source_version.startswith("registry version 0.18.10 ") and target_tag == "v0.18.11":
                    http_policy_upgrade = True
                elif source_version.startswith("registry version 0.18.11 ") and target_tag == "v0.18.12":
                    migration = "058"
                    http_policy_upgrade = True
                elif source_version.startswith("registry version 0.18.12 ") and target_tag == "v0.18.13":
                    migration = "059"
                    http_policy_upgrade = True
                elif source_version.startswith("registry version 0.18.14 ") and target_tag == "v0.18.15":
                    migration = "060"
                elif source_version.startswith("registry version 0.18.16 ") and target_tag == "v0.18.17":
                    migration = "061"
                elif source_version.startswith("registry version 0.18.18 ") and target_tag == "v0.18.19":
                    migration = "062"
            config = root / "config.yaml"
            legacy_boundary = (
                f"  allowedNetworks: ['{redis_ip}/32']\n  allowedNetworksAsBoundary: true\n  allowedPorts: [6379]\n"
                if previous_image else ""
            )
            # Explicit runs own the fixture's execution evidence. Keep the scheduler
            # from claiming a newly created check during a manual CLI run.
            config.write_text(f"""server:
  tlsMode: {'auto' if transport == 'https' else 'disabled'}
  tlsHosts: [localhost, 127.0.0.1]
  httpPort: {9701 if transport == 'https' else 0}
  logLevel: error
health:
{legacy_boundary}  checkInterval: 1h
  workerCount: 2
agents:
  enabled: {'true' if migration in ('053', '055', '057', '058', '059') else 'false'}
  coreUrl: https://localhost:9700
""", encoding="utf-8")
            child_env = os.environ.copy()
            # Do not inherit a developer's Alauda credential or registry overrides.
            for key in list(child_env):
                if key.startswith(("ALAUDA_", "REGISTRY_")):
                    del child_env[key]
            create_args = ["--name", core, "--network", prefix, "-p", "127.0.0.1::9700",
                           "-v", prefix + ":/data", "-e", "REGISTRY_CONFIG=/tmp/fixture.yaml"]
            if migration == "052":
                child_env["ALAUDA_INFISICAL_CUSTODY_KEY"] = base64.b64encode(secrets.token_bytes(32)).decode()
                create_args += ["-e", "ALAUDA_INFISICAL_CUSTODY_KEY"]
            if database == "postgres":
                child_env["POSTGRES_PASSWORD"] = secrets.token_hex(24)
                docker("run", "-d", "--name", pg, "--network", prefix, "-e", "POSTGRES_PASSWORD",
                       "-e", "POSTGRES_USER=fixture", "-e", "POSTGRES_DB=fixture",
                       "postgres:16-alpine", env=child_env)
                containers.append(pg)
                # The image's temporary initialization server accepts Unix sockets
                # before the final TCP server starts. Core connects over TCP.
                wait_for(lambda: subprocess.run(["docker", "exec", pg, "pg_isready", "-h", "127.0.0.1", "-U", "fixture", "-d", "fixture"],
                         capture_output=True, timeout=5).returncode == 0, "PostgreSQL")
                child_env["ALAUDA_DATABASE_URL"] = (
                    f"postgres://fixture:{child_env['POSTGRES_PASSWORD']}@{pg}:5432/fixture?sslmode=disable")
                create_args += ["-e", "ALAUDA_STORAGE_PROVIDER=postgres", "-e", "ALAUDA_DATABASE_URL",
                                "-e", "ALAUDA_POSTGRES_MINIMUM_TLS_MODE=disable"]

            def create(candidate):
                docker("create", *create_args, candidate, env=child_env)
                containers.append(core)
                docker("cp", str(config), core + ":/tmp/fixture.yaml")
                docker("start", core)
                wait_for(lambda: ready(core), "Alauda")

            create(previous_image or image)
            ca = root / "ca.crt"
            if transport == "https":
                docker("cp", core + ":/data/tls/ca.crt", str(ca))
                tls = ssl.create_default_context(cafile=str(ca))
            else:
                tls = ssl.create_default_context()

            def origin():
                port = docker("port", core, "9700/tcp").split(":")[-1]
                context = json.loads(docker("context", "inspect"))[0]
                host = urllib.parse.urlparse(os.environ.get("DOCKER_HOST") or context["Endpoints"]["docker"]["Host"])
                if host.scheme == "ssh":
                    # Keep fixture ports on remote loopback; forward only this test port.
                    if port not in tunnels:
                        with socket.socket() as listener:
                            listener.bind(("127.0.0.1", 0))
                            local_port = listener.getsockname()[1]
                        target = (host.username + "@" if host.username else "") + host.hostname
                        command = ["ssh", "-N", "-o", "BatchMode=yes", "-o", "ExitOnForwardFailure=yes",
                                   "-o", "ConnectTimeout=10", "-L", f"127.0.0.1:{local_port}:127.0.0.1:{port}"]
                        if host.port:
                            command += ["-p", str(host.port)]
                        command.append(target)
                        process = subprocess.Popen(command, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                            creationflags=subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0)
                        tunnels[port] = (local_port, process)

                        def connected():
                            try:
                                with socket.create_connection(("127.0.0.1", local_port), timeout=1):
                                    return True
                            except OSError:
                                return False
                        wait_for(connected, "Docker SSH fixture tunnel", seconds=15)
                    port = str(tunnels[port][0])
                return f"{transport}://127.0.0.1:{port}"

            def api(path, body=None, method=None, expected=200, machine_token=None, sequence=None):
                headers = {"Authorization": "Bearer " + (token if machine_token is None else machine_token),
                           "Content-Type": "application/json"}
                if machine_token is not None:
                    headers["Alauda-Protocol"] = "1"
                    if sequence is not None:
                        headers["Alauda-Sequence"] = str(sequence)
                req = urllib.request.Request(origin() + path,
                    data=None if body is None else json.dumps(body).encode(),
                    method=method or ("GET" if body is None else "POST"),
                    headers=headers)
                try:
                    response = urllib.request.urlopen(req, context=tls, timeout=12)
                except urllib.error.HTTPError as error:
                    response = error
                with response:
                    assert response.code == expected, f"API {path}: {response.code}, expected {expected}"
                    raw = response.read()
                    return json.loads(raw) if raw else None

            credential = docker("exec", core, "cat", "/data/bootstrap-admin-credential").splitlines()
            username, password = credential[0].removeprefix("username: "), credential[1]
            token = api("/api/v1/auth/login", {"username": username, "password": password})["token"]
            password = secrets.token_urlsafe(32)
            api("/api/v1/auth/password", {"newPassword": password, "confirmPassword": password}, expected=204)
            token = api("/api/v1/auth/login", {"username": username, "password": password})["token"]

            def cli(*args, expected=0, value=False, credential=None):
                env = child_env.copy()
                env["ALAUDA_TOKEN"] = token if credential is None else credential
                trust = ["-e", "SSL_CERT_FILE=/data/tls/ca.crt"] if transport == "https" else []
                text = docker("exec", "-e", "ALAUDA_TOKEN", *trust, core, "alauda", "--server",
                              f"{transport}://127.0.0.1:9700", "--output", "value" if value else "json",
                              *args, env=env, expected=expected,
                              operation="alauda " + " ".join(args[:3]))
                if value or expected != 0:
                    return text
                return json.loads(text) if text else None

            # Inspect help from the shipped executable; unsupported operations use API fixtures.
            docker("exec", core, "alauda", "--help")
            docker("exec", core, "alauda", "health", "checks", "create", "--help")
            assert cli("auth", "me")["user"]["username"] == username
            cli("auth", "me", credential="invalid-fixture-token", expected=3)
            cli("services", "register", expected=2)
            source = cli("environments", "create", "--key", "source", "--display-name", "Smoke source")
            dest = cli("environments", "create", "--key", "destination", "--display-name", "Smoke destination")
            service = cli("services", "create", "--name", "SmokeRedis")
            registration = cli("services", "register", "--name", "SmokeRedis", "--environment", "source",
                               "--instance", "redis", "--address", redis_ip, "--kind", "redis", "--port", "6379")
            expected_endpoint = redis_ip + ":6379"
            assert cli("services", "resolve", "SmokeRedis", "--environment", "source", value=True) == expected_endpoint
            cli("services", "resolve", "SmokeRedis", "--environment", "SOURCE", expected=5)
            check_args = ["--service", "SmokeRedis", "--environment", "source", "--instance", "redis"]
            cli("health", "checks", "create", *check_args, "--name", "pending", "--endpoint", "default",
                "--type", "redis", "--enabled=false")
            assert cli("services", "resolve", "SmokeRedis", "--environment", "source", value=True) == expected_endpoint
            cli("services", "resolve", "SmokeRedis", "--environment", "source", "--health", "healthy", expected=7)

            http_policy_path = "/api/v1/settings/tls/http-api"
            if previous_image:
                retained = api("/api/v1/security/network-policies", {
                    "name": "Retained denial", "justification": "Upgrade persistence fixture",
                    "action": "Deny", "destinationType": "IP", "destination": redis_ip,
                    "ports": "6380", "protocol": "redis", "environmentId": source["id"],
                    "serviceId": service["id"], "executionSource": "Core", "enabled": False,
                }, expected=201)
                if migration == "052":
                    seed_secret_bindings(api, dest["id"], redis_ip)
                elif migration == "060":
                    cli("environments", "create", "--key", "primary-fixture", "--display-name", "Primary fixture")
                    cli("services", "create", "--name", "PrimaryFixture")
                    for name, port in [("default", "8081"), ("canary", "8082")]:
                        cli("services", "register", "--name", "PrimaryFixture", "--environment", "primary-fixture",
                            "--instance", name, "--address", "fixture.example", "--kind", "http", "--port", port)
                elif migration == "061":
                    cli("environments", "create", "--key", "backfill-stage", "--display-name", "Backfill stage")
                    cli("environments", "create", "--key", "backfill-prod", "--display-name", "Backfill production")
                    cli("services", "create", "--name", "PrimaryBackfill")
                    api("/api/v1/services/PrimaryBackfill/instances", {
                        "environment": "backfill-stage",
                        "environments": ["backfill-stage", "backfill-prod"],
                        "instance": {"name": "shared", "address": "fixture.example"},
                        "endpoints": [{"name": "default", "kind": "http", "port": 8081}],
                    })
                    api("/api/v1/services/PrimaryBackfill/instances", {
                        "environment": "backfill-stage",
                        "instance": {"name": "disabled", "address": "fixture.example", "enabled": False},
                        "endpoints": [{"name": "default", "kind": "http", "port": 8082}],
                    })
                    before_backfill = "/api/v1/discovery/PrimaryBackfill/resolve?instance=shared&environment="
                    assert not api(before_backfill + "backfill-prod")["instance"]["primary"]
                elif migration == "062":
                    event_environments = []
                    for key in ("event-stream-first", "event-stream-second"):
                        event_environment = cli("environments", "create", "--key", key, "--display-name", key)
                        event_environments.append(event_environment["id"])
                        review = cli("environment", "delete", event_environment["id"], "--preview")
                        cli("environment", "delete", event_environment["id"], "--confirm-name", key,
                            "--revision", review["revision"])

                    def upgrade_events():
                        listed = api("/registry.v1.EventService/ListEvents", {"type": "environment.deleted"})["events"]
                        return [next(event for event in listed if event["resourceId"] == environment)
                                for environment in event_environments]

                    legacy_events = upgrade_events()
                elif migration in ("053", "055", "057", "058", "059"):
                    agent_home = cli("environments", "create", "--key", "agent-home", "--display-name", "Smoke Agent home")
                    invitation = api("/api/v1/settings/agents/enrollments", {
                        "name": "Migration fixture Agent", "environmentIds": [agent_home["id"], dest["id"]],
                    }, expected=201)
                    prior_identity = api("/agent/v1/enroll", {"hostname": "smoke", "architecture": "amd64", "version": "0.18.6"},
                                         expected=201, machine_token=invitation["enrollmentToken"])

                if migration in ("055", "057", "058", "059"):
                    local_check = api("/registry.v1.HealthService/CreateHealthCheck", {
                        "name": "Agent upgrade fixture", "type": "HEALTH_CHECK_TYPE_TCP", "enabled": True,
                        "intervalSeconds": 3600, "timeoutSeconds": 3,
                        "failuresBeforeUnhealthy": 1, "successesBeforeHealthy": 1,
                        "directTarget": {"environmentId": agent_home["id"], "address": redis_ip, "port": 6379},
                    })["healthCheck"]["id"]
                    api("/api/v1/security/network-policies", {
                        "name": "Agent upgrade fixture", "justification": "Isolated Agent preservation fixture",
                        "action": "Allow", "destinationType": "IP", "destination": redis_ip, "ports": "6379",
                        "protocol": "tcp", "environmentId": agent_home["id"], "serviceId": "*",
                        "executionSource": "Agent", "enabled": True,
                    }, expected=201)
                    definition = {"configurationId": local_check, "environmentId": agent_home["id"],
                                  "serviceId": "", "host": redis_ip, "port": 6379, "protocol": "tcp",
                                  "verificationObjective": "NetworkReachability"}
                    revision = hashlib.sha256(json.dumps(definition, separators=(",", ":")).encode()).hexdigest()
                    session = api("/agent/v1/auth/token", method="POST", machine_token=prior_identity["credential"])
                    beat = {"readiness": "Ready", "version": source_version.split()[2], "configurationId": local_check,
                        "configurationRevision": revision, "policyRevision": "b" * 64, "executorId": str(uuid.uuid4()),
                        "timeoutSeconds": 5}
                    api("/agent/v1/heartbeat", beat, expected=204, machine_token=session["token"], sequence=1)
                    api("/api/v1/settings/agents/" + prior_identity["agentId"] + "/assignment", {"checkId": local_check},
                        method="PUT")
                    if migration == "059":
                        source_schedule = api("/agent/v1/schedule/sync", {"schemaVersion": 1, "pendingResults": 0, "dataGaps": 0},
                                              machine_token=session["token"], sequence=2)
                        api("/agent/v1/schedule/ack", {"grantId": source_schedule["grantId"], "revision": source_schedule["revision"]},
                            expected=204, machine_token=session["token"], sequence=3)
                        retained_request = cli("health", "checks", "run", "--check-id", local_check, "--agent-id", prior_identity["agentId"])
                        assert retained_request["state"] == "Pending"
                        assert cli("health", "requests", "cancel", retained_request["id"]) is None
                if http_policy_upgrade:
                    previous_policy = api(http_policy_path)
                    api(http_policy_path, {"revision": previous_policy["revision"], "allowHttp": True,
                        "allowedHttpNetworks": ["192.168.0.0/24"], "confirmed": True}, method="PUT")

                if migration or http_policy_upgrade:
                    def query(sql):
                        result = docker("exec", pg, "psql", "-U", "fixture", "-d", "fixture", "-XAt",
                                        "-v", "ON_ERROR_STOP=1", "-c", sql)
                        return (result + "\n").encode() if result else b""

                    verify_migration = migration_probe(query, source_version, target_tag, migration)
                docker("stop", "--time", "15", core)
                docker("rm", core)
                containers.remove(core)
                create(image)
                if migration or http_policy_upgrade:
                    verify_migration()
                if migration == "060":
                    resolve = "/api/v1/discovery/PrimaryFixture/resolve?environment=primary-fixture"
                    legacy = api(resolve)
                    assert legacy["instance"]["name"] == "default" and not legacy["instance"]["primary"]
                    api("/api/v1/services/PrimaryFixture/instances", {
                        "environment": "primary-fixture", "instance": {"name": "canary", "primary": True},
                    })
                    assert cli("services", "resolve", "PrimaryFixture", "--environment", "primary-fixture", value=True) == "http://fixture.example:8082"
                    named = api(resolve + "&instance=default")
                    assert named["instance"]["name"] == "default" and named["endpoint"]["port"] == 8081
                    print("PASS migration 060 discovery: legacy fallback, primary assignment and explicit instance selection.", flush=True)
                if migration == "061":
                    assert not api(before_backfill + "backfill-stage")["instance"]["primary"]
                    assert api(before_backfill + "backfill-prod")["instance"]["primary"]
                    print("PASS migration 061: shared singleton assigned only in its unambiguous environment.", flush=True)
                if migration == "062":
                    assert upgrade_events() == legacy_events, "Migration changed durable event history"
                    resume = urllib.request.Request(origin() + "/api/v1/events/watch", headers={
                        "Authorization": "Bearer " + token, "Last-Event-ID": legacy_events[0]["id"],
                    })
                    with urllib.request.urlopen(resume, context=tls, timeout=6) as stream:
                        assert stream.readline().strip() == b"id: " + legacy_events[1]["id"].encode()
                    print("PASS migration 062: legacy event IDs, data and ordered stream replay.", flush=True)
                if migration in ("053", "055", "057", "058", "059"):
                    api("/agent/v1/auth/status", method="POST", expected=204, machine_token=prior_identity["credential"])
                if migration in ("055", "057", "058", "059"):
                    retained_agent = api("/api/v1/settings/agents/" + prior_identity["agentId"])
                    assert retained_agent["assignedCheck"] == local_check
                if migration in ("058", "059"):
                    agent_path = "/api/v1/settings/agents/" + prior_identity["agentId"]
                    session = api("/agent/v1/auth/token", method="POST", machine_token=prior_identity["credential"])
                    if migration == "059":
                        assert cli("health", "requests", "get", retained_request["id"])["status"] == "Cancelled"
                        beat = {"readiness": "Ready", "version": "0.18.13", "configurationId": "",
                                "configurationRevision": "", "policyRevision": "c" * 64, "executorId": beat["executorId"],
                                "timeoutSeconds": 5, "centralPolicy": {"networks": [redis_ip + "/32"], "ports": "6379", "protocols": ["tcp"]}}
                        time.sleep(2.1)
                    api("/agent/v1/heartbeat", beat, expected=204, machine_token=session["token"], sequence=1)
                    schedule = api("/agent/v1/schedule/sync", {"schemaVersion": 1, "pendingResults": 0, "dataGaps": 0},
                                   machine_token=session["token"], sequence=2)
                    synchronized = next(check for check in schedule["checks"] if check["id"] == local_check)
                    if migration == "059":
                        assert synchronized["centralPolicy"] and schedule["networkPolicy"]["agentId"] == prior_identity["agentId"]
                        assert len(schedule["networkPolicy"]["rules"]) == 1
                    request_body = {"healthCheckId": local_check, "requiredRevision": synchronized["revision"]}
                    rejection = api(agent_path + "/test", request_body, expected=409)
                    assert rejection["code"] == "AgentMonitorNotSynchronized"
                    api("/agent/v1/schedule/ack", {"grantId": schedule["grantId"], "revision": schedule["revision"]},
                        expected=204, machine_token=session["token"], sequence=3)
                    assert cli("health", "agents", "monitors", prior_identity["agentId"])[0]["status"] == "Synchronized"
                    queued = cli("health", "checks", "run", "--check-id", local_check, "--agent-id", prior_identity["agentId"])
                    assert queued["state"] == "Pending"
                    assert cli("health", "requests", "cancel", queued["id"]) is None
                    assert cli("health", "requests", "get", queued["id"])["status"] == "Cancelled"
                    if migration == "059":
                        applied = cli("health", "agents", "inspect", prior_identity["agentId"])
                        assert applied["synchronization"]["appliedNetworkRevision"] == schedule["networkPolicy"]["revision"]
                    print(f"PASS migration {migration}: original Agent identity, per-monitor acknowledgment and shipped queue CLI.", flush=True)
                restored = cli("security", "network-policies", "show", retained["id"])
                assert restored["id"] == retained["id"] and restored["version"] == retained["version"]
                assert restored["action"] == "Deny" and not restored["enabled"]
                api("/api/v1/security/network-policies/" + restored["id"], {"version": restored["version"]}, method="DELETE", expected=200)
                assert cli("services", "resolve", "SmokeRedis", "--environment", "source", value=True) == expected_endpoint

            retained_http_policy = None
            if transport == "https":
                current_http = api(http_policy_path)
                if "sourceNetworkMode" in current_http:
                    assert current_http["sourceNetworkMode"] == "private-only"
                    if http_policy_upgrade:
                        assert current_http["allowHttp"] and current_http["allowedHttpNetworks"] == ["192.168.0.0/24"]
                    assert cli("security", "http-api", "configuration")["revision"] == current_http["revision"]
                    source_policy = root / "http-source-policy.json"
                    requested = {"revision": current_http["revision"], "allowHttp": True,
                                 "sourceNetworkMode": "private-and-shared",
                                 "allowedHttpNetworks": ["::ffff:100.107.180.164"]}

                    def put_source_file(value):
                        source_policy.write_text(json.dumps(value), encoding="utf-8")
                        docker("cp", str(source_policy), core + ":/tmp/http-source-policy.json")

                    put_source_file(requested)
                    path_args = ("--file", "/tmp/http-source-policy.json")
                    assert cli("security", "http-api", "validate", *path_args)["sourceNetworks"] == [
                        {"cidr": "100.107.180.164/32", "classification": "Shared IPv4"}]
                    cli("security", "http-api", "configure", *path_args, expected=2)
                    put_source_file({**requested, "confirmed": True})
                    retained_http_policy = cli("security", "http-api", "configure", *path_args)
                    assert retained_http_policy["allowedHttpNetworks"] == ["100.107.180.164/32"]
                    assert retained_http_policy["sourceNetworkMode"] == "private-and-shared"
                    print(f"PASS {database}/https: shipped CLI shared CIDR classification, confirmation and apply.", flush=True)

            docker("exec", core, "alauda", "security", "secret-cache", "--help")
            cache_policy = cli("security", "secret-cache", "configuration")
            assert cache_policy["enabled"] and cache_policy["defaultTTLSeconds"] == 300
            assert cache_policy["maxEntries"] == 1000 and not cache_policy["allowExpiredSecrets"]
            cli("security", "secret-cache", "configuration", credential="invalid-fixture-token", expected=3)
            cache_file = root / "secret-cache.json"
            cache_file.write_text(json.dumps({**cache_policy, "defaultTTLSeconds": 60}), encoding="utf-8")
            docker("cp", str(cache_file), core + ":/tmp/secret-cache.json")
            updated_cache_policy = cli("security", "secret-cache", "configure", "--file", "/tmp/secret-cache.json")
            assert updated_cache_policy["revision"] == cache_policy["revision"] + 1
            assert updated_cache_policy["defaultTTLSeconds"] == 60
            invalidated_cache_policy = cli("security", "secret-cache", "invalidate-all")
            assert invalidated_cache_policy == {**updated_cache_policy, "revision": updated_cache_policy["revision"] + 1}

            cli("health", "checks", "create", *check_args, "--name", "ping", "--endpoint", "default",
                "--type", "redis", "--interval-seconds", "86400", "--set", "operation=redis-ping", "--set", "tlsMode=disable")
            denied = cli("health", "checks", "run", *check_args, "--name", "ping")
            assert not denied["success"] and denied["evidence"]["diagnosticCode"] == "PolicyDenied"
            def rule_command(operation, rule, *ids):
                request = root / "rule.json"
                request.write_text(json.dumps(rule), encoding="utf-8")
                docker("cp", str(request), core + ":/tmp/rule.json")
                return cli("security", "network-policies", operation, *ids, "--file", "/tmp/rule.json")

            rule_input = {"name": "Smoke Redis", "justification": "",
                "action": "Allow", "destinationType": "IP", "destination": redis_ip, "ports": "6379",
                "protocol": "redis", "environmentId": source["id"], "serviceId": service["id"],
                "executionSource": "Core", "enabled": True}
            allow = rule_command("create", rule_input)
            # Diagnostics use the exact shipped CLI and the authoritative saved scope.
            docker("exec", core, "alauda", "security", "network-policies", "evaluate", "--help")
            configuration = cli("security", "network-policies", "configuration")
            assert configuration["policyVersion"]
            if not previous_image:
                assert configuration["defaultAction"] == "Deny"
                assert not configuration["deploymentBoundary"]["allowedPorts"]
            assert cli("security", "network-policies", "show", allow["id"])["enabled"]
            policies = cli("security", "network-policies", "list", "--page-size", "100")
            assert any(item["id"] == allow["id"] for item in policies["items"])
            checks = api("/api/v1/health/checks?serviceId=" + service["id"] + "&environmentId=" + source["id"])["items"]
            saved = next(item for item in checks if item["name"] == "ping")
            evaluation = root / "evaluation.json"
            evaluation.write_text(json.dumps({"healthCheckId": saved["id"]}))
            docker("cp", str(evaluation), core + ":/tmp/evaluation.json")
            explanation = cli("security", "network-policies", "evaluate", "--file", "/tmp/evaluation.json")
            assert explanation["decision"] == "Allowed" and explanation["matchedRuleId"] == allow["id"]
            assert explanation["evaluationPhase"] == "Static" and explanation["networkConnectivity"] == "NotTested"
            assert explanation["destination"]["protocol"] == "redis" and explanation["executionSource"] == "Core"
            assert explanation["serviceId"] == service["id"] and explanation["environmentId"] == source["id"]

            result = cli("health", "checks", "run", *check_args, "--name", "ping")
            assert result["policy"]["reasonCode"] == explanation["reasonCode"] and result["policy"]["evaluationPhase"] == "Runtime"
            assert result["success"], "Redis PING/PONG verification failed: " + str(result.get("evidence", {}).get("diagnosticCode", "no diagnostic code"))
            results = cli("health", "results", "list", "--service", "SmokeRedis", "--environment", "source")
            assert results["results"] and results["results"][0]["success"], "Redis PING/PONG failed"
            rule_input["action"] = "Deny"
            deny = rule_command("create", rule_input)
            explanation = cli("security", "network-policies", "evaluate", "--file", "/tmp/evaluation.json")
            assert explanation["decision"] == "Denied" and explanation["reasonCode"] == "ExplicitDenyRule"
            blocked = cli("health", "checks", "run", *check_args, "--name", "ping")
            assert not blocked["success"], "Deny precedence lost"
            assert blocked["policy"]["reasonCode"] == explanation["reasonCode"] == "ExplicitDenyRule"
            assert cli("security", "network-policies", "blocked")["items"]
            rule_command("delete", {"version": deny["version"]}, deny["id"])
            allow["enabled"] = False
            allow = rule_command("update", allow, allow["id"])
            assert cli("security", "network-policies", "evaluate", "--file", "/tmp/evaluation.json")["decision"] == "Denied"
            allow["enabled"] = True
            allow = rule_command("update", allow, allow["id"])
            assert cli("security", "network-policies", "evaluate", "--file", "/tmp/evaluation.json")["decision"] == "Allowed"
            # Source-scoped authority must be resolved explicitly before transfer.
            rule_command("delete", {"version": allow["version"]}, allow["id"])

            # Administrative restrictions affect discovery independently of monitoring.
            cli("services", "register", "--name", "SmokeRedis", "--environment", "source", "--instance", "redis", "--enabled=false")
            if migration == "061":
                cli("services", "resolve", "SmokeRedis", "--environment", "source", expected=5)
                assert api("/api/v1/discovery/SmokeRedis/resolve?environment=source", expected=404)["code"] == "primary_instance_unavailable"
            else:
                cli("services", "resolve", "SmokeRedis", "--environment", "source", expected=7)
            cli("services", "register", "--name", "SmokeRedis", "--environment", "source", "--instance", "redis", "--enabled=true")

            empty = cli("environments", "create", "--key", "empty", "--display-name", "Smoke empty")
            review = cli("environment", "delete", empty["id"], "--preview")
            assert not review["blocked"] and review["services"] == 0
            cli("environment", "delete", empty["id"], "--confirm-name", "Smoke empty", "--revision", review["revision"])
            review = cli("environment", "delete", source["id"], "--preview")
            assert review["blocked"], "Missing destination accepted"
            review = cli("environment", "delete", source["id"], "--preview", "--destination-id", dest["id"])
            assert not review["blocked"] and review["services"] == 1 and review["instances"] == 1, "Environment transfer fixture inventory changed"
            cli("environment", "delete", source["id"], "--destination-id", dest["id"], "--confirm-name", review["name"], "--revision", review["revision"])
            assert cli("services", "resolve", "SmokeRedis", "--environment", "destination", value=True) == expected_endpoint
            cli("services", "resolve", "SmokeRedis", "--environment", "source", expected=5)
            instances = cli("services", "instances", "SmokeRedis", "--environment", "destination")
            attempts = cli("security", "network-policies", "blocked")["items"]
            assert any(row["matchedRuleId"] == deny["id"] and row["environmentId"] == source["id"]
                       for row in attempts), "Historical denial lost its original environment"
            assert instances["instances"][0]["id"] == registration["instance"]["id"], "Instance identity changed"
            restart_rule = rule_command("create", {**rule_input, "environmentId": dest["id"], "enabled": False})
            restart_revision = cli("security", "network-policies", "configuration")["policyVersion"]
            docker("stop", "--time", "15", core)
            assert docker("inspect", "-f", "{{.State.ExitCode}}", core) == "0", "Core did not shut down gracefully"
            docker("start", core)
            wait_for(lambda: ready(core), "Alauda restart")
            saved_after_restart = cli("security", "network-policies", "show", restart_rule["id"])
            assert saved_after_restart["version"] == restart_rule["version"] and not saved_after_restart["enabled"]
            assert cli("security", "network-policies", "configuration")["policyVersion"] == restart_revision
            assert cli("security", "secret-cache", "configuration") == invalidated_cache_policy
            if retained_http_policy is not None:
                assert cli("security", "http-api", "configuration") == retained_http_policy
            assert all(row["id"] != allow["id"] for row in cli("security", "network-policies", "list", "--page-size", "100")["items"])
            assert cli("services", "resolve", "SmokeRedis", "--environment", "destination", value=True) == expected_endpoint
            if transport == "https":
                try:
                    urllib.request.urlopen(origin() + "/readyz", timeout=3)
                    raise AssertionError("Private TLS CA unexpectedly trusted without provisioning")
                except urllib.error.URLError:
                    pass
            print(f"PASS {database}/{transport}: shipped CLI auth, registry, unmonitored discovery, Redis, lifecycle, identity, secret cache policy, restart" +
                  (", previous-release upgrade" if previous_image else ""), flush=True)
        finally:
            for _, process in tunnels.values():
                process.terminate()
                try:
                    process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait(timeout=5)
            for container in reversed(containers):
                docker("rm", "-f", container)
            for volume in volumes:
                docker("volume", "rm", volume)
            docker("network", "rm", prefix)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--image", required=True)
    parser.add_argument("--previous-image", help="Initialize data with the previous release before upgrading")
    parser.add_argument("--database", choices=["sqlite", "postgres", "both"], default="both")
    parser.add_argument("--transport", choices=["http", "https", "both"], default="both")
    args = parser.parse_args()
    try:
        for db in ["sqlite", "postgres"] if args.database == "both" else [args.database]:
            for transport in ["http", "https"] if args.transport == "both" else [args.transport]:
                exercise(args.image, db, transport, args.previous_image)
    except Exception as error:
        # Never emit captured API bodies, subprocess output or credential-bearing URLs.
        print(f"FAIL distribution validation: {type(error).__name__}: {error}", flush=True)
        raise SystemExit(1) from None
