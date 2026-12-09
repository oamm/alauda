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
    fingerprints = {sql: hashlib.sha256(query(sql)).digest() for sql in (DEFINITIONS, POLICY, BINDINGS)}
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
        expected_records = {SCHEMA: hashlib.sha256(schema).digest()} | fingerprints
        for sql, expected in expected_records.items():
            result = docker("exec", clone, "psql", "-U", "postgres", "-d", "alauda", "-XAt", "-v", "ON_ERROR_STOP=1", "-c", sql)
            if hashlib.sha256(result).digest() != expected:
                raise RuntimeError("Isolated restore changed schema, health definitions, bindings, or Network policy")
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
        if (ingress(args.origin, ca) != leaf or query(SCHEMA) != schema
                or any(hashlib.sha256(query(sql)).digest() != digest for sql, digest in fingerprints.items())):
            raise RuntimeError("HTTPS identity or persisted monitoring configuration changed during cutover")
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
