"""Run the opt-in workload audit against a disposable loopback PostgreSQL database."""

import argparse
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("bin", type=Path, help="Directory containing PostgreSQL executables")
    parser.add_argument("--phases", default="ABCDEFGH")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--plans", action="store_true")
    mode.add_argument("--cadence", action="store_true", help="Observe 10, 15, 30 and 60 second monitors")
    mode.add_argument("--contracts", action="store_true", help="Run the full Go suite against the disposable server")
    options = parser.parse_args()
    if not set(options.phases) <= set("ABCDEFGH") or not options.phases:
        parser.error("--phases must contain letters A through H")

    def binary(name):
        return options.bin.resolve() / (name + (".exe" if os.name == "nt" else ""))

    with tempfile.TemporaryDirectory(prefix="alauda-performance-audit-") as temporary:
        directory = Path(temporary)
        data = directory / "data"
        password_file = directory / "postgres-password"
        password = secrets.token_hex(24)
        descriptor = os.open(password_file, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        with os.fdopen(descriptor, "w") as handle:
            handle.write(password + "\n")
        try:
            subprocess.run([binary("initdb"), "-D", data, "-U", "alauda_fixture", "--encoding=UTF8",
                            "--no-locale", "--auth=scram-sha-256", "--pwfile=" + str(password_file)],
                           stdout=subprocess.DEVNULL, check=True, timeout=45)
        finally:
            password_file.unlink()

        with socket.socket() as socket_probe:
            socket_probe.bind(("127.0.0.1", 0))
            port = str(socket_probe.getsockname()[1])

        with (directory / "postgres.log").open("w", encoding="utf-8") as log:
            server = subprocess.Popen([binary("postgres"), "-D", data, "-h", "127.0.0.1", "-p", port],
                                      stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT)
            try:
                for _ in range(100):
                    if server.poll() is not None:
                        raise RuntimeError("The isolated PostgreSQL process exited during startup")
                    result = subprocess.run([binary("pg_isready"), "-q", "-h", "127.0.0.1", "-p", port], timeout=3)
                    if result.returncode == 0:
                        break
                    time.sleep(0.15)
                else:
                    raise RuntimeError("The isolated PostgreSQL server did not become ready")

                environment = dict(os.environ, ALAUDA_AUDIT="1", ALAUDA_AUDIT_ENGINE="postgres", ALAUDA_AUDIT_PHASES=options.phases,
                                   ALAUDA_AUDIT_POSTGRES=f"postgres://alauda_fixture:{password}@127.0.0.1:{port}/postgres?sslmode=disable")
                if options.contracts:
                    environment["ALAUDA_TEST_POSTGRES_URL"] = environment.pop("ALAUDA_AUDIT_POSTGRES")
                    subprocess.run(["go", "test", "./...", "-count=1"], env=environment, check=True, timeout=600)
                else:
                    target = ("^TestPerformanceAuditPlans$" if options.plans else
                              "^TestPerformanceAuditCadence$" if options.cadence else "^TestPerformanceAudit$")
                    subprocess.run(["go", "test", "-tags", "perf_audit sqlite_trace", "./internal/server",
                                    "-run", target, "-v", "-count=1"], env=environment, check=True, timeout=600)
            finally:
                if server.poll() is None:
                    subprocess.run([binary("pg_ctl"), "-D", data, "-w", "-t", "15", "-m", "fast", "stop"],
                                   stdout=subprocess.DEVNULL, timeout=20, check=True)
                    server.wait(timeout=10)


if __name__ == "__main__":
    main()
