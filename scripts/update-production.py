#!/usr/bin/env python3
"""Upgrade a standalone, managed-HTTPS Alauda Core backed by PostgreSQL."""

import argparse
from contextlib import contextmanager
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import socket
import ssl
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid


def run(args, *, env=None, data=None, timeout=120, check=True):
    result = subprocess.run(args, env=env, input=data, capture_output=True, timeout=timeout)
    if check and result.returncode:
        raise RuntimeError(f"{args[0]} {args[1]} failed (exit {result.returncode})")
    return result


def docker(*args, **kwargs):
    return run(["docker", *args], **kwargs).stdout


def inspect(kind, value):
    return json.loads(docker(kind, "inspect", value))[0]


def existing(name):
    return run(["docker", "container", "inspect", name], check=False).returncode == 0


def environment(container):
    return dict(item.split("=", 1) for item in container["Config"]["Env"])


def published_image(version):
    api = "https://api.github.com/repos/oamm/alauda"

    def get(path):
        request = urllib.request.Request(api + path, headers={"User-Agent": "alauda-production-updater"})
        with urllib.request.urlopen(request, timeout=20) as response:
            return json.load(response)

    release = get("/releases/tags/" + version)
    images = re.findall(r"^- Verified Core image: (oamm/alauda@sha256:[0-9a-f]{64})\s*$", release["body"], re.M)
    tag = get("/git/ref/tags/" + version)["object"]
    if release["draft"] or release["prerelease"] or release["tag_name"] != version or len(images) != 1 or tag["type"] != "tag":
        raise RuntimeError("The version needs a published stable release with a verified Core digest and annotated tag")
    revision = get("/git/tags/" + tag["sha"])["object"]
    if revision["type"] != "commit":
        raise RuntimeError("The annotated tag must reference a commit")
    return images[0], revision["sha"]


def wait_ready(name, command=("registry", "probe"), duration=85):
    deadline = time.monotonic() + duration
    while time.monotonic() < deadline and inspect("container", name)["State"]["Running"]:
        if run(["docker", "exec", name, *command], timeout=12, check=False).returncode == 0:
            return
        time.sleep(1)
    raise RuntimeError(f"Readiness deadline exceeded for {name}")


def ingress(origin, ca):
    context = ssl.create_default_context(cadata=ca.decode())
    leaf = None
    for path, expected in [("/readyz", 200), ("/", 200), ("/api/v1/settings/agents", 401)]:
        with_socket = http.client.HTTPSConnection(origin.hostname, origin.port, context=context, timeout=8)
        try:
            with_socket.connect()
            identity = hashlib.sha256(with_socket.sock.getpeercert(binary_form=True)).hexdigest()
            if leaf is not None and leaf != identity:
                raise RuntimeError("HTTPS presented inconsistent server identities")
            leaf = identity
            with_socket.request("GET", path)
            if with_socket.getresponse().status != expected:
                raise RuntimeError(f"Production HTTPS did not return {expected} for {path}")
        finally:
            with_socket.close()
    return leaf


def create(name, configuration):
    conn = http.client.HTTPConnection("localhost", timeout=30)
    conn.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    try:
        conn.sock.settimeout(30)
        conn.sock.connect("/var/run/docker.sock")
        conn.request("POST", "/containers/create?name=" + urllib.parse.quote(name, safe=""),
                     json.dumps(configuration), {"Content-Type": "application/json"})
        if conn.getresponse().status != 201:
            raise RuntimeError("Docker rejected the replacement container configuration")
    finally:
        conn.close()


def pipe(source, destination, *, env=None):
    with subprocess.Popen(source, env=env, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL) as producer:
        try:
            result = subprocess.run(destination, stdin=producer.stdout, capture_output=True, timeout=150)
            producer.stdout.close()
            status = producer.wait(timeout=15)
        finally:
            if producer.poll() is None:
                producer.kill()
        if status or result.returncode:
            raise RuntimeError("Backup or restore pipeline failed")


def postgres_command(settings, image, program, *args):
    pg = {"PG" + key: settings["ALAUDA_POSTGRES_" + field] for key, field in [
        ("USER", "USER"), ("PASSWORD", "PASSWORD"), ("HOST", "HOST"), ("PORT", "PORT"),
        ("DATABASE", "DATABASE"), ("SSLMODE", "SSLMODE"),
    ]}
    pg["PGCONNECT_TIMEOUT"] = "5"
    options = [arg for key in pg for arg in ("-e", key)]
    return ["docker", "run", "--rm", "--network", "bridge", "--add-host",
            "host.docker.internal:host-gateway", *options, "--entrypoint", program, image, *args], os.environ | pg


SCHEMA = "SELECT name FROM migrations ORDER BY name"
DEFINITIONS = "SELECT row_to_json(h)::text FROM (SELECT id, instance_id, endpoint_id, metadata, direct_credential_envelope FROM health_checks ORDER BY id) h"
POLICY = "SELECT version, default_action, authorization_document FROM network_policy_revision WHERE id=1"
BINDINGS = "SELECT row_to_json(b)::text FROM health_secret_bindings b ORDER BY check_id"
REGISTERED_SECRETS = b"049_registered_secrets.sql\n"
SECRET_CACHE_AND_INSTANCE_ENVIRONMENTS = b"050_secret_cache.sql\n051_instance_environments.sql\n"
SECRET_ENVIRONMENT_SCOPE = b"052_secret_environment_scope.sql\n"
AGENT_HOST_PIN = b"053_agent_host_pin.sql\n"
AGENT_EXECUTION = b"054_agent_execution_capabilities.sql\n055_agent_draft_jobs.sql\n"
AGENT_AUTONOMY = b"056_agent_monitor_dispatch.sql\n057_autonomous_agent_schedule.sql\n"
AGENT_EXECUTION_REQUESTS = b"058_agent_execution_requests.sql\n"
AGENT_NETWORK_POLICY = b"059_agent_network_policy.sql\n"
PRIMARY_INSTANCES = b"060_primary_instances.sql\n"
PRIMARY_INSTANCE_BACKFILL = b"061_backfill_primary_instances.sql\n"
EVENT_STREAM_POSITION = b"062_event_stream_position.sql\n"


def rows(table, fields, order="id"):
    return f"SELECT row_to_json(r)::text FROM (SELECT {fields} FROM {table} ORDER BY {order}) r"


def preservation_plan(source_version, target_version, schema):
    checks = [("health definitions", DEFINITIONS, DEFINITIONS), ("Network policy", POLICY, POLICY)]
    if target_version == "v0.18.19" and source_version.startswith("registry version 0.18.18 "):
        if not schema.endswith(PRIMARY_INSTANCE_BACKFILL):
            raise RuntimeError("The v0.18.19 upgrade requires migration 061 as the source schema head")
        memberships = rows("instance_environments", "instance_id,environment_id,primary_deployment_id", "instance_id,environment_id")
        checks += [
            ("instance memberships and primary assignments", memberships, memberships),
            ("credential bindings", BINDINGS, BINDINGS),
            ("event stream positions", "SELECT 'valid'", """SELECT 'valid'
                WHERE EXISTS (SELECT 1 FROM event_stream_tail WHERE id=1 AND position>=
                    COALESCE((SELECT MAX(stream_position) FROM events WHERE stream_position>0),0))
                AND NOT EXISTS (SELECT 1 FROM events WHERE stream_position<=0)"""),
        ]
        return schema + EVENT_STREAM_POSITION, checks
    if target_version == "v0.18.17" and source_version.startswith("registry version 0.18.16 "):
        if not schema.endswith(PRIMARY_INSTANCES):
            raise RuntimeError("The v0.18.17 upgrade requires migration 060 as the source schema head")
        # Derive the expected result from the source without executing the migration.
        expected_assignments = rows(
            """instance_environments membership
            LEFT JOIN instance_environment_scope scope
                ON scope.instance_id=membership.instance_id AND scope.environment_id=membership.environment_id
            LEFT JOIN service_instances instance ON instance.id=scope.instance_id
            LEFT JOIN services service ON service.id=scope.service_id AND service.deleted_at IS NULL""",
            """membership.instance_id, membership.environment_id,
            CASE WHEN membership.primary_deployment_id IS NOT NULL THEN membership.primary_deployment_id
                 WHEN instance.enabled AND service.id IS NOT NULL
                      AND NOT EXISTS (SELECT 1 FROM instance_environment_scope peer
                                      WHERE peer.deployment_id=scope.deployment_id AND peer.instance_id<>scope.instance_id)
                      AND NOT EXISTS (SELECT 1 FROM instance_environments slot
                                      WHERE slot.primary_deployment_id=scope.deployment_id)
                 THEN scope.deployment_id END AS primary_deployment_id""",
            "membership.instance_id,membership.environment_id",
        )
        instances = rows("service_instances", "id,deployment_id,name,address,port,description,enabled,tags,metadata,deleted_at")
        endpoints = rows("endpoints", "id,instance_id,name,kind,port,path,enabled,tags,metadata,primary_endpoint,deleted_at")
        checks += [
            ("instance memberships and primary assignments", expected_assignments,
             rows("instance_environments", "instance_id,environment_id,primary_deployment_id", "instance_id,environment_id")),
            ("instance registrations", instances, instances),
            ("endpoint registrations", endpoints, endpoints),
            ("credential bindings", BINDINGS, BINDINGS),
        ]
        return schema + PRIMARY_INSTANCE_BACKFILL, checks
    if target_version == "v0.18.15" and source_version.startswith("registry version 0.18.14 "):
        if not schema.endswith(AGENT_NETWORK_POLICY):
            raise RuntimeError("The v0.18.15 upgrade requires migration 059 as the source schema head")
        memberships = "instance_id,environment_id"
        instances = rows("service_instances", "id,deployment_id,name,address,port,description,enabled,tags,metadata,deleted_at")
        endpoints = rows("endpoints", "id,instance_id,name,kind,port,path,enabled,tags,metadata,primary_endpoint,deleted_at")
        checks += [
            ("instance memberships and unassigned primaries",
             rows("instance_environments", memberships + ",NULL::text AS primary_deployment_id", memberships),
             rows("instance_environments", memberships + ",primary_deployment_id", memberships)),
            ("instance registrations", instances, instances),
            ("endpoint registrations", endpoints, endpoints),
            ("credential bindings", BINDINGS, BINDINGS),
        ]
        return schema + PRIMARY_INSTANCES, checks
    if target_version == "v0.18.13" and source_version.startswith("registry version 0.18.12 "):
        if not schema.endswith(AGENT_EXECUTION_REQUESTS):
            raise RuntimeError("The v0.18.13 upgrade requires migration 058 as the source schema head")
        agents = "id,name,display_name,environment_id,identity_mode,identity_hash,certificate_fingerprint,certificate_pem,local_host_pin"
        monitors = rows("health_checks", "id,execution_agent_id,execution_environment_id,direct_environment_id,"
                        "direct_address,direct_port,direct_path,updated_at,agent_next_due,agent_owner_id,agent_authorized_until")
        snapshots = "agent_id,revision,local_policy,checks_json,request_poll_seconds"
        jobs = "SELECT row_to_json(job)::text FROM monitoring_agent_jobs job ORDER BY id"
        grants = rows("monitoring_agent_environments", "agent_id,environment_id", "agent_id,environment_id")
        applied = rows("monitoring_agent_applied_checks", "agent_id,check_id,revision,policy_revision,applied_at", "agent_id,check_id")
        authorizations = rows("monitoring_agent_schedule_grants", "id,agent_id,revision,issued,expires")
        http = "SELECT document,revision FROM application_settings WHERE setting_key='http_api_transport'"
        checks += [
            ("network rule documents", rows("network_policy_rules", "id,version,document"),
             rows("network_policy_rules", "id,version,policy_document AS document")),
            ("Agent identities and hostname pins", rows("monitoring_agents", agents + ",''::text AS ceiling"),
             rows("monitoring_agents", agents + ",deployment_ceiling AS ceiling")),
            ("Agent environment grants", grants, grants),
            ("Agent monitor assignments and due times", monitors, monitors),
            ("Agent jobs and evidence", jobs, jobs),
            ("Agent snapshots", rows("monitoring_agent_schedule_snapshots", snapshots + ",''::text AS network_revision", "agent_id,revision"),
             rows("monitoring_agent_schedule_snapshots", snapshots + ",network_revision", "agent_id,revision")),
            ("Agent authorization grants", authorizations, authorizations),
            ("Agent monitor acknowledgments", applied, applied),
            ("credential bindings", BINDINGS, BINDINGS),
            ("HTTP source policy", http, http),
        ]
        return schema + AGENT_NETWORK_POLICY, checks
    if target_version == "v0.18.12" and source_version.startswith("registry version 0.18.11 "):
        if not schema.endswith(AGENT_AUTONOMY):
            raise RuntimeError("The v0.18.12 upgrade requires migration 057 as the source schema head")
        agents = rows("monitoring_agents", "id,name,display_name,environment_id,identity_mode,identity_hash,"
                      "certificate_fingerprint,certificate_pem,local_host_pin")
        grants = rows("monitoring_agent_environments", "agent_id,environment_id", "agent_id,environment_id")
        checks_sql = rows("health_checks", "id,execution_agent_id,execution_environment_id,direct_environment_id,"
                          "direct_address,direct_port,direct_path,agent_next_due,agent_owner_id,agent_authorized_until")
        job_fields = "id,agent_id,check_id,config_rev,policy_rev,central_rev,objective,issued,deadline,"
        jobs_before = rows("monitoring_agent_jobs", job_fields +
                           "CASE WHEN state='Pending' AND draft IS NOT NULL THEN 'Cancelled' ELSE state END AS state,"
                           "finished,report,draft,schedule_grant,leased_definition,lease_execution_until")
        jobs_after = rows("monitoring_agent_jobs", job_fields +
                          "state,finished,report,draft,schedule_grant,leased_definition,lease_execution_until")
        snapshots = rows("monitoring_agent_schedule_snapshots", "agent_id,revision,local_policy,checks_json",
                         "agent_id,revision")
        authorizations = rows("monitoring_agent_schedule_grants", "id,agent_id,revision,issued,expires")
        http = "SELECT document,revision FROM application_settings WHERE setting_key='http_api_transport'"
        checks += [("credential bindings", BINDINGS, BINDINGS), ("Agent identities and hostname pins", agents, agents),
                   ("Agent environment grants", grants, grants), ("Agent monitor assignments and due times", checks_sql, checks_sql),
                   ("Agent jobs and evidence", jobs_before, jobs_after), ("Agent snapshots", snapshots, snapshots),
                   ("Agent authorization grants", authorizations, authorizations), ("HTTP source policy", http, http)]
        return schema + AGENT_EXECUTION_REQUESTS, checks
    if target_version == "v0.18.11" and source_version.startswith("registry version 0.18.10 "):
        transport = "SELECT document,revision FROM application_settings WHERE setting_key='http_api_transport'"
        return schema, checks + [("credential bindings", BINDINGS, BINDINGS), ("HTTP source policy", transport, transport)]
    if target_version == "v0.18.10" and source_version.startswith("registry version 0.18.9 "):
        if not schema.endswith(AGENT_EXECUTION):
            raise RuntimeError("The v0.18.10 upgrade requires migration 055 as the source schema head")
        agents = rows("monitoring_agents", "id,name,display_name,environment_id,identity_mode,identity_hash,"
                      "certificate_fingerprint,certificate_pem,local_host_pin")
        grants = rows("monitoring_agent_environments", "agent_id,environment_id", "agent_id,environment_id")
        targets = rows("health_checks", "id,direct_environment_id,direct_address,direct_port,direct_path,execution_environment_id")
        jobs = rows("monitoring_agent_jobs", "id,agent_id,check_id,config_rev,policy_rev,central_rev,objective,issued,deadline,state,finished,report,draft")
        assigned_before = rows("(SELECT * FROM monitoring_agents WHERE assigned_check IS NOT NULL) a",
                               "id AS agent_id,assigned_check AS check_id,next_due", "agent_id,check_id")
        assigned_after = rows("(SELECT * FROM health_checks WHERE execution_agent_id IS NOT NULL) h",
                              "execution_agent_id AS agent_id,id AS check_id,agent_next_due AS next_due", "agent_id,check_id")
        checks += [("credential bindings", BINDINGS, BINDINGS), ("Agent identities and hostname pins", agents, agents),
                   ("Agent environment grants", grants, grants), ("Health Check targets", targets, targets),
                   ("Agent jobs and evidence", jobs, jobs), ("Agent monitor assignments and due times", assigned_before, assigned_after)]
        return schema + AGENT_AUTONOMY, checks
    if target_version == "v0.18.9" and source_version.startswith("registry version 0.18.8 "):
        if not schema.endswith(AGENT_HOST_PIN):
            raise RuntimeError("The v0.18.9 upgrade requires migration 053 as the source schema head")
        agents = rows("monitoring_agents", "id,name,display_name,environment_id,identity_mode,identity_hash,"
                      "certificate_fingerprint,certificate_pem,assigned_check,local_host_pin")
        grants = rows("monitoring_agent_environments", "agent_id,environment_id", "agent_id,environment_id")
        targets = rows("health_checks", "id,direct_environment_id,direct_address,direct_port,direct_path,execution_environment_id")
        checks += [("credential bindings", BINDINGS, BINDINGS),
                   ("Agent identities, assignments and hostname pins", agents, agents),
                   ("Agent environment grants", grants, grants),
                   ("Health Check targets", targets, targets)]
        return schema + AGENT_EXECUTION, checks
    if target_version == "v0.18.7" and source_version.startswith("registry version 0.18.6 "):
        if not schema.endswith(SECRET_ENVIRONMENT_SCOPE):
            raise RuntimeError("The v0.18.7 upgrade requires migration 052 as the source schema head")
        agent = ("id,name,display_name,environment_id,identity_mode,identity_hash,certificate_fingerprint,"
                 "certificate_pem,assigned_check")
        grants = rows("monitoring_agent_environments", "agent_id,environment_id", "agent_id,environment_id")
        checks += [("credential bindings", BINDINGS, BINDINGS),
                   ("Agent identities and assignments", rows("monitoring_agents", agent + ",''::text AS local_host_pin"),
                    rows("monitoring_agents", agent + ",local_host_pin")),
                   ("Agent environment grants", grants, grants)]
        return schema + AGENT_HOST_PIN, checks
    if target_version in ("v0.18.5", "v0.18.6") and source_version.startswith("registry version 0.18.4 "):
        if not schema.endswith(SECRET_CACHE_AND_INSTANCE_ENVIRONMENTS):
            raise RuntimeError(f"The {target_version} upgrade requires migration 051 as the source schema head")
        for label, table, fields, order in [
            ("secret providers", "secret_providers", "*", "id"),
            ("registered secret definitions", "secret_references", "*", "id"),
            ("instance environments", "instance_environments", "instance_id,environment_id", "instance_id,environment_id"),
            ("check execution environments", "health_checks", "id,execution_environment_id", "id"),
        ]:
            probe = rows(table, fields, order)
            checks.append((label, probe, probe))
        group = "id,name,description,environment_id,enabled,revision,created_at,updated_at,created_by,updated_by"
        members = "group_id,secret_id,alias"
        binding = "check_id,credential_id,username_id,group_id,username_group_id,document"
        checks += [
            ("secret groups", rows("secret_groups", group + ",'null'::text AS environment_ids"),
             rows("secret_groups", group + ",environment_ids")),
            ("secret group mappings", rows("secret_group_members", members + ",secret_id AS mapping_id", members),
             rows("secret_group_members", members + ",mapping_id", members)),
            ("credential bindings", rows("health_secret_bindings", binding +
             ",CASE WHEN group_id IS NOT NULL THEN credential_id END AS credential_mapping_id"
             ",CASE WHEN username_group_id IS NOT NULL THEN username_id END AS username_mapping_id", "check_id"),
             rows("health_secret_bindings", binding + ",credential_mapping_id,username_mapping_id", "check_id")),
        ]
        return schema + SECRET_ENVIRONMENT_SCOPE, checks
    if target_version == "v0.18.1" and source_version.startswith("registry version 0.18.0 "):
        if not schema.endswith(REGISTERED_SECRETS):
            raise RuntimeError("The v0.18.1 upgrade requires migration 049 as the source schema head")
        reference = "id,provider_id,revision,document,name,service_id,environment_id,enabled,envelope"
        registry = "service_instances i JOIN service_deployments d ON d.id=i.deployment_id"
        registered_checks = "health_checks h LEFT JOIN " + registry + " ON i.id=h.instance_id"
        # Keep the original definitions and compare the migrated associations separately.
        checks += [
            ("registered instance memberships", rows(registry, "i.id AS instance_id,d.environment_id", "i.id,d.environment_id"),
             rows("instance_environments", "instance_id,environment_id", "instance_id,environment_id")),
            ("registered check execution environments", rows(registered_checks, "h.id,d.environment_id AS execution_environment_id", "h.id"),
             rows("health_checks", "id,execution_environment_id")),
            ("registered secret definitions", rows("secret_references", reference), rows("secret_references", reference)),
            ("credential bindings", BINDINGS, BINDINGS),
        ]
        for label, table in [("instances", "service_instances"), ("endpoints", "endpoints"),
                             ("secret providers", "secret_providers"), ("secret groups", "secret_groups")]:
            checks.append((label, rows(table, "*"), rows(table, "*")))
        members = rows("secret_group_members", "group_id,secret_id,alias", "group_id,secret_id")
        checks.append(("secret group members", members, members))
        return schema + SECRET_CACHE_AND_INSTANCE_ENVIRONMENTS, checks
    if target_version != "v0.18.0" or not source_version.startswith("registry version 0.17.0 "):
        return schema, checks + [("credential bindings", BINDINGS, BINDINGS)]
    if not schema.endswith(b"048_independent_health_checks.sql\n"):
        raise RuntimeError("The v0.18.0 upgrade requires migration 048 as the source schema head")
    reference = "id,provider_id,revision,document,name,service_id,environment_id,enabled"
    group = "id,name,description,enabled,revision,created_at,updated_at,created_by,updated_by"
    old_members = rows("secret_references WHERE group_id IS NOT NULL",
                       "group_id,id AS secret_id,COALESCE(NULLIF(document::jsonb->>'alias',''),'value') AS alias",
                       "group_id,id")
    old_bindings = rows("health_secret_bindings b JOIN secret_references c ON c.id=b.credential_id "
                        "LEFT JOIN secret_references u ON u.id=b.username_id",
                        "b.check_id,b.credential_id,b.username_id,"
                        "CASE WHEN c.group_id=b.document::jsonb->>'groupId' THEN c.group_id END AS group_id,"
                        "CASE WHEN u.group_id=b.document::jsonb->>'groupId' THEN u.group_id END AS username_group_id,"
                        "b.document", "b.check_id")
    checks += [
        ("secret providers", rows("secret_providers", "*"), rows("secret_providers", "*")),
        ("secret references", rows("secret_references", reference + ",''::text AS envelope"),
         rows("secret_references", reference + ",envelope")),
        ("secret groups", rows("secret_groups", group + ",''::text AS environment_id"),
         rows("secret_groups", group + ",environment_id")),
        ("secret group members", old_members, rows("secret_group_members", "group_id,secret_id,alias", "group_id,secret_id")),
        ("credential bindings", old_bindings, rows("health_secret_bindings",
         "check_id,credential_id,username_id,group_id,username_group_id,document", "check_id")),
    ]
    return schema + REGISTERED_SECRETS, checks


def snapshot(query, checks, column):
    return {label: hashlib.sha256(query(checks_sql[column])).digest()
            for label, *checks_sql in checks}


def verify_snapshot(query, schema, checks, fingerprints, context):
    if query(SCHEMA) != schema:
        raise RuntimeError(f"{context} has an unexpected migration journal")
    actual = snapshot(query, checks, 1)
    for label, expected in fingerprints.items():
        if actual[label] != expected:
            raise RuntimeError(f"{context} did not preserve {label}")


@contextmanager
def upgrade_lock(directory):
    import fcntl

    directory.mkdir(mode=0o700, parents=True, exist_ok=True)
    if directory.is_symlink() or directory.stat().st_uid != os.geteuid() or directory.stat().st_mode & 0o077:
        raise RuntimeError("The backup directory must be private and owned by the operator")
    fd = os.open(directory / ".update.lock", os.O_CREAT | os.O_WRONLY | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, "w") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield


def update(args):
    os.umask(0o077)
    if os.geteuid() != 0 or os.environ.get("DOCKER_HOST") or os.environ.get("DOCKER_CONTEXT"):
        raise RuntimeError("Run on the Docker host as root using its local Docker socket")
    if json.loads(docker("context", "inspect"))[0]["Endpoints"]["docker"]["Host"] != "unix:///var/run/docker.sock":
        raise RuntimeError("The active Docker context must use the host's local socket")
    key = args.backup_key
    if key.is_symlink() or not key.is_file() or key.stat().st_uid != 0 or key.stat().st_mode & 0o077:
        raise RuntimeError("Use an existing root-owned backup key file with private permissions")
    gpg = ["gpg", "--batch", "--no-tty", "--pinentry-mode", "loopback", "--passphrase-file", str(key)]
    old = inspect("container", args.container)
    settings = environment(old)
    host_config = old["HostConfig"]
    if (settings.get("ALAUDA_STORAGE_PROVIDER") != "postgres" or host_config["NetworkMode"] != "bridge"
            or host_config["AutoRemove"] or old["State"].get("Health", {}).get("Status") != "healthy"
            or any(label.startswith("com.docker.compose.") for label in old["Config"].get("Labels") or {})):
        raise RuntimeError("Expected a healthy standalone PostgreSQL Core on Docker's default bridge")
    volumes = [mount for mount in old["Mounts"] if mount["Type"] == "volume" and mount["Destination"] == "/data"]
    files = [mount for mount in old["Mounts"] if mount["Type"] == "bind" and not mount["RW"] and Path(mount["Source"]).is_file()]
    if len(volumes) != 1 or len(volumes) + len(files) != len(old["Mounts"]):
        raise RuntimeError("Expected a named Core data volume and optional read-only configuration files")
    volume = inspect("volume", volumes[0]["Name"])
    if volume["Driver"] != "local" or volume.get("Options"):
        raise RuntimeError("Expected a locally managed Docker data volume")
    ca = docker("exec", args.container, "cat", "/data/tls/ca.crt")
    leaf = ingress(args.origin, ca)
    image, revision = published_image(args.version)
    docker("pull", image, timeout=180)
    candidate = inspect("image", image)
    labels = candidate["Config"]["Labels"]
    if labels.get("org.opencontainers.image.revision") != revision or labels.get("org.opencontainers.image.version") != args.version[1:]:
        raise RuntimeError("Published image labels do not match the requested release")
    container_version = docker("run", "--rm", "--network", "none", "--entrypoint", "registry", image, "version").decode().strip()
    if f"registry version {args.version[1:]} (commit: {revision[:7]}," not in container_version:
        raise RuntimeError("The Core binary does not match the release identity")
    if candidate["Id"] == old["Image"]:
        print(f"{args.version} is already running and passed HTTPS readiness.")
        return
    pg_image = inspect("image", args.postgres_image)["Id"]
    source_version = docker("exec", args.container, "registry", "version").decode().strip()

    def query(sql):
        command, env = postgres_command(settings, pg_image, "psql", "-XAt", "-v", "ON_ERROR_STOP=1", "-c", sql)
        return run(command, env=env).stdout

    def backup(directory):
        directory.mkdir(mode=0o700)
        enc = gpg + ["--symmetric", "--cipher-algo", "AES256", "--output"]
        run(enc + [str(directory / "container.json.gpg")], data=json.dumps(old).encode())
        for index, mount in enumerate(files):
            run(enc + [str(directory / f"bind-{index}.gpg"), mount["Source"]])
        pg, env = postgres_command(settings, pg_image, "pg_dump", "--format=custom", "--no-password")
        pipe(pg, enc + [str(directory / "database.gpg")], env=env)
        pipe(["tar", "-C", volume["Mountpoint"], "-cf", "-", "."], enc + [str(directory / "data.tar.gpg")])

    stamp = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime()) + "-" + uuid.uuid4().hex[:8]
    directory = args.backup_directory / f"{args.version}-{stamp}"
    directory.mkdir(mode=0o700)
    backup(directory / "rehearsal")
    print(f"Encrypted rehearsal backup saved to {directory}", flush=True)
    schema = query(SCHEMA)
    expected_schema, checks = preservation_plan(source_version, args.version, schema)
    fingerprints = snapshot(query, checks, 0)
    clone = "alauda-rehearsal-" + uuid.uuid4().hex[:12]
    app = clone + "-core"
    password = secrets.token_urlsafe(32)
    docker("volume", "create", clone)
    try:
        mountpoint = inspect("volume", clone)["Mountpoint"]
        decrypt = gpg + ["--decrypt"]
        rehearsal = directory / "rehearsal"
        pipe(decrypt + [str(rehearsal / "data.tar.gpg")], ["tar", "-C", mountpoint, "-xf", "-"])
        docker("run", "-d", "--name", clone, "--network", "none", "-e", "POSTGRES_PASSWORD", pg_image,
               env=os.environ | {"POSTGRES_PASSWORD": password})
        wait_ready(clone, ("pg_isready", "-h", "127.0.0.1", "-U", "postgres"))
        docker("exec", clone, "createdb", "-U", "postgres", "alauda")
        pipe(decrypt + [str(rehearsal / "database.gpg")], ["docker", "exec", "-i", clone,
             "pg_restore", "-U", "postgres", "-d", "alauda", "--single-transaction", "--no-owner", "--no-acl"])
        clone_env = settings | {"ALAUDA_POSTGRES_HOST": "127.0.0.1", "ALAUDA_POSTGRES_PORT": "5432",
                                "ALAUDA_POSTGRES_USER": "postgres", "ALAUDA_POSTGRES_PASSWORD": password,
                                "ALAUDA_POSTGRES_DATABASE": "alauda", "ALAUDA_POSTGRES_SSLMODE": "disable",
                                "ALAUDA_DATABASE_URL": f"postgres://postgres:{password}@127.0.0.1:5432/alauda?sslmode=disable",
                                "ALAUDA_POSTGRES_MINIMUM_TLS_MODE": "disable"}
        options = [arg for key in clone_env for arg in ("-e", key)]
        readonly = [arg for mount in files for arg in ("-v", f'{mount["Source"]}:{mount["Destination"]}:ro')]
        docker("run", "-d", "--name", app, "--network", "container:" + clone, "-v", clone + ":/data",
               *readonly, *options, image, env=os.environ | clone_env)
        wait_ready(app)
        def clone_query(sql):
            return docker("exec", clone, "psql", "-U", "postgres", "-d", "alauda",
                          "-XAt", "-v", "ON_ERROR_STOP=1", "-c", sql)

        verify_snapshot(clone_query, expected_schema, checks, fingerprints, "Isolated restore")
        if docker("exec", app, "cat", "/data/tls/ca.crt") != ca:
            raise RuntimeError("Isolated restore changed the Core CA")
    finally:
        for name in (app, clone):
            if existing(name):
                docker("rm", "-f", "-v", name)
        docker("volume", "rm", clone)
    print("Isolated PostgreSQL restore and Core readiness passed.", flush=True)
    if args.rehearse_only:
        return

    retained = f"{args.container}-before-{args.version}-{stamp}"
    config = old["Config"] | {"HostConfig": host_config, "Image": image}
    if config["Hostname"] == old["Id"][:12]:
        config.pop("Hostname")
    config["Labels"] = {name: value for name, value in (config.get("Labels") or {}).items()
                        if not name.startswith(("org.opencontainers.image.", "dev.alauda."))}
    stopped = renamed = False
    try:
        if inspect("container", args.container)["Id"] != old["Id"]:
            raise RuntimeError("The source container changed during rehearsal")
        docker("stop", "-t", "30", args.container)
        stopped = True
        if query(SCHEMA) != schema or snapshot(query, checks, 0) != fingerprints:
            raise RuntimeError("Production monitoring or credential configuration changed during rehearsal")
        backup(directory / "cutover")
        docker("rename", args.container, retained)
        renamed = True
        create(args.container, config)
        docker("start", args.container)
        wait_ready(args.container)
        current = inspect("container", args.container)
        mounts = lambda container: sorted(container["Mounts"], key=lambda mount: mount["Destination"])
        if (current["Image"] != candidate["Id"] or environment(current) != settings
                or current["HostConfig"] != host_config or mounts(current) != mounts(old)):
            raise RuntimeError("Replacement image or runtime settings did not match the approved cutover")
        if ingress(args.origin, ca) != leaf:
            raise RuntimeError("Production HTTPS identity changed during cutover")
        verify_snapshot(query, expected_schema, checks, fingerprints, "Production cutover")
        print(f"Production ready: {container_version}\nDigest: {image}\nPrevious container: {retained}\nEncrypted backups: {directory}", flush=True)
    except BaseException:
        if stopped and query(SCHEMA) == schema:
            if renamed:
                if existing(args.container):
                    if inspect("container", args.container)["Image"] != candidate["Id"]:
                        raise RuntimeError("Another container took the production name during cutover")
                    docker("rm", "-f", args.container)
                docker("rename", retained, args.container)
            docker("start", args.container)
            wait_ready(args.container)
            ingress(args.origin, ca)
            print("Restored the previous Core and verified HTTPS readiness.", flush=True)
        elif stopped:
            print(f"Schema changed. Recover using the encrypted cutover backup in {directory}.", flush=True)
        raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version", help="Published version tag such as v0.17.0")
    parser.add_argument("--origin", required=True, type=urllib.parse.urlsplit, help="Production HTTPS origin")
    parser.add_argument("--backup-directory", required=True, type=Path, help="Private directory on the Docker host")
    parser.add_argument("--backup-key", required=True, type=Path, help="Existing GPG passphrase file on the Docker host")
    parser.add_argument("--postgres-image", required=True, help="Installed PostgreSQL image matching the database major version")
    parser.add_argument("--container", default="alauda")
    parser.add_argument("--ssh-target", help="Run on the Docker host over an existing SSH connection")
    parser.add_argument("--rehearse-only", action="store_true", help="Verify the backup and candidate while production stays online")
    args = parser.parse_args()
    if (not re.fullmatch(r"v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)", args.version)
            or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]*", args.container)
            or args.origin.scheme != "https" or not args.origin.hostname or args.origin.username is not None
            or args.origin.path not in ("", "/") or args.origin.query or args.origin.fragment):
        parser.error("Provide a stable version tag, a Docker container name, and an HTTPS origin")
    if args.ssh_target:
        original = sys.argv[1:]
        index = original.index("--ssh-target") if "--ssh-target" in original else None
        remote = original[:index] + original[index + 2:] if index is not None else [a for a in original if not a.startswith("--ssh-target=")]
        return subprocess.run(["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "--", args.ssh_target,
                               "python3 - " + shlex.join(remote)], input=Path(__file__).read_bytes()).returncode
    with upgrade_lock(args.backup_directory):
        update(args)
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except (RuntimeError, OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        # Docker can include credentials in command errors and inspect payloads.
        print(str(error) if type(error) is RuntimeError else f"Update failed ({type(error).__name__}). Check the host and retained backup.", file=sys.stderr)
        raise SystemExit(1) from None
