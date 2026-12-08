// Build-time identity only. VERSION is shared with Core; conformance fixtures
// exercise the same naming contract in Go and Vite.
export function buildMetadata(
  base: string | undefined,
  input: Record<string, string | undefined>,
) {
  const valid = (s: string) =>
    /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$/.test(
      s,
    ) &&
    !s
      .split("+")[0]
      .split("-")
      .slice(1)
      .join("-")
      .split(".")
      .some((p) => /^0\d+$/.test(p));
  const raw = (input.BUILD_VERSION ?? "").trim().replace(/^v/, "");
  let version = valid(raw) ? raw : (base ?? "");
  if (!valid(version))
    throw new Error(
      "internal/buildinfo/VERSION must contain a valid Semantic Version.",
    );
  const [core, metadata = ""] = version.split("+");
  const [product, ...parts] = core.split("-"),
    pre = parts.join("-");
  const hash = input.BUILD_COMMIT;
  const commit =
    hash && /^[0-9a-f]{7,64}$/.test(hash) ? hash.slice(0, 7) : undefined;
  const at =
    input.BUILD_DATE &&
    /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/.test(
      input.BUILD_DATE,
    )
      ? new Date(input.BUILD_DATE)
      : undefined;
  const buildDate =
    at && !Number.isNaN(at.getTime())
      ? at.toISOString().replace(".000Z", "Z")
      : undefined;
  const modified =
    input.BUILD_MODIFIED === "true"
      ? true
      : input.BUILD_MODIFIED === "false"
        ? false
        : undefined;
  const branch =
    input.BUILD_BRANCH &&
    input.BUILD_BRANCH.length <= 1024 &&
    !/[\r\n\0]/.test(input.BUILD_BRANCH)
      ? input.BUILD_BRANCH
      : undefined;
  let kind = input.BUILD_TYPE;
  if (!kind)
    kind = metadata.startsWith("local")
      ? "legacy-local"
      : /^dev(?:\.|$)/.test(pre)
        ? "development"
        : valid(raw)
          ? "local"
          : "development";
  if (kind === "release" && (!valid(raw) || modified)) kind = "local";
  let buildType: string;
  if (kind === "release") {
    buildType = pre
      ? (["alpha", "beta", "rc"].find(
          (k) => pre === k || pre.startsWith(k + "."),
        ) ?? "prerelease")
      : "release";
  } else if (kind === "local" || kind === "legacy-local") {
    version =
      kind === "legacy-local"
        ? version
        : (["alpha", "beta", "rc"].some(
            (k) => pre === k || pre.startsWith(k + "."),
          )
            ? core
            : product) +
          "+local" +
          (buildDate ? "." + buildDate.slice(0, 10).replace(/-/g, "") : "") +
          (commit ? "." + commit : "");
    buildType = "local";
  } else {
    version = product + "-dev" + (commit ? "+" + commit : "");
    buildType = "development";
  }
  const productVersion =
    buildType === "development" ? product : version.split("+")[0];
  const channel =
    buildType === "development"
      ? "development"
      : productVersion.includes("-")
        ? "prerelease"
        : "stable";
  return {
    application: "Alauda",
    version,
    productVersion,
    buildType,
    channel,
    commit,
    buildDate,
    modified,
    branch,
  };
}
