import * as Popover from "@radix-ui/react-popover";
import { Info } from "lucide-react";
import {
  createContext,
  useContext,
  useEffect,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";
import { getCoreBuild, type ApplicationBuild } from "../api";
import { Button, Card, Textarea } from "./ui";
import "./application-build.css";

declare const __ALAUDA_WEB_BUILD__: ApplicationBuild;
export const webBuild = __ALAUDA_WEB_BUILD__;

type BuildState = { core?: ApplicationBuild; pending?: boolean };
const BuildContext = createContext<BuildState>({});

export function useCoreBuild() {
  return useContext(BuildContext).core;
}

export function ApplicationBuildProvider({
  children,
}: {
  children: ReactNode;
}) {
  const [state, setState] = useState<BuildState>({ pending: true });
  useEffect(() => {
    const controller = new AbortController();
    const timeout = window.setTimeout(() => {
      controller.abort();
      setState({});
    }, 5000);
    void getCoreBuild(controller.signal)
      .then(
        (core) => {
          if (!controller.signal.aborted) setState({ core });
        },
        () => {
          if (!controller.signal.aborted) setState({});
        },
      )
      .finally(() => window.clearTimeout(timeout));
    return () => {
      window.clearTimeout(timeout);
      controller.abort();
    };
  }, []);
  return (
    <BuildContext.Provider value={state}>{children}</BuildContext.Provider>
  );
}

const channels = {
  development: "Development",
  prerelease: "Prerelease",
  stable: "Stable",
};

// All UI consumers use this projection, including compatibility with older Core
// responses. The technical identifier is retained verbatim for troubleshooting.
export function describeBuild(build: ApplicationBuild) {
  const raw = build.version.replace(/^v/, "");
  const core = raw.split("+")[0];
  const match = /^(\d+\.\d+\.\d+)(?:-(.+))?$/.exec(core);
  const pre = match?.[2] ?? "";
  let type = build.buildType;
  if (!type) {
    type = /\+local(?:\.|$)/.test(raw)
      ? "local"
      : /^dev(?:\.|$)/.test(pre) || raw === "dev"
        ? "development"
        : (["rc", "beta", "alpha"].find(
            (k) => pre === k || pre.startsWith(k + "."),
          ) ?? (pre ? "prerelease" : "release"));
  }
  if (build.modified && type !== "development") type = "local";
  const product =
    build.productVersion ??
    (type === "development" ||
    (type === "local" && !/^(rc|beta|alpha)(?:\.|$)/.test(pre))
      ? match?.[1]
      : match?.[0]);
  const labels: Record<string, string> = {
    release: "Official release",
    local: "Local",
    development: "Development",
    rc: "Release candidate",
    beta: "Beta",
    alpha: "Alpha",
    prerelease: "Prerelease",
  };
  const badges: Record<string, string> = {
    local: "LOCAL",
    development: "DEV",
    rc: "RC",
    beta: "BETA",
    alpha: "ALPHA",
    prerelease: "PRERELEASE",
  };
  const commit =
    build.commit && /^[a-f0-9]{7,64}$/.test(build.commit)
      ? build.commit.slice(0, 7)
      : undefined;
  const channel = build.channel && channels[build.channel];
  return {
    product,
    type,
    name: labels[type] ?? "Unofficial",
    badge: badges[type] ?? (type === "release" ? undefined : "LOCAL"),
    commit,
    technical: raw === "dev" ? raw : "v" + raw,
    channel:
      (type === "local" || type === "development") && channel === "Stable"
        ? "Stable base"
        : channel,
  };
}

const narrowBuildQuery = "(max-width: 767px)";
function subscribeBuildViewport(listener: () => void) {
  const query = window.matchMedia?.(narrowBuildQuery);
  query?.addEventListener("change", listener);
  return () => query?.removeEventListener("change", listener);
}
const narrowBuildViewport = () =>
  window.matchMedia?.(narrowBuildQuery).matches ?? false;

export function SidebarApplicationBuild() {
  const { core } = useContext(BuildContext);
  const build = core ?? webBuild;
  const view = describeBuild(build);
  const narrow = useSyncExternalStore(
    subscribeBuildViewport,
    narrowBuildViewport,
    () => false,
  );
  const [copy, setCopy] = useState<"copied" | "manual">();
  const rows: [string, string | undefined][] = [
    ["Version", view.product],
    ["Build type", view.name],
    ["Release channel", view.channel],
    ["Commit", view.commit],
    ["Build date", build.buildDate],
    ["Branch", build.branch],
    ["Source state", sourceState(build)],
  ];
  const report = [
    ...rows
      .filter((row) => row[1])
      .map(([label, value]) => label + ": " + value),
    "Full version: " + view.technical,
    "Component: " + (core ? "Core" : "Web"),
  ].join("\n");
  async function copyBuild() {
    try {
      await navigator.clipboard.writeText(report);
      setCopy("copied");
    } catch {
      setCopy("manual");
    }
  }
  return (
    <div className="alauda-sidebar-build">
      <div
        className="alauda-sidebar-build-text"
        role="group"
        aria-label="Application version"
      >
        <div className="alauda-sidebar-build-heading">
          <span>
            {view.product ? "v" + view.product : "Version unavailable"}
          </span>
          {view.badge && (
            <span
              className="alauda-build-badge"
              data-type={view.type}
              title={view.name}
            >
              {view.badge}
            </span>
          )}
        </div>
        {view.commit && (
          <span className="alauda-sidebar-build-id">Build {view.commit}</span>
        )}
      </div>
      <Popover.Root onOpenChange={() => setCopy(undefined)}>
        <Popover.Trigger asChild>
          <Button
            variant="ghost"
            className="alauda-build-info-trigger"
            aria-label="View build information"
          >
            <Info size={14} aria-hidden="true" />
          </Button>
        </Popover.Trigger>
        <Popover.Portal>
          <Popover.Content
            className="alauda-options alauda-build-popover"
            aria-label="Build information"
            side={narrow ? "top" : "right"}
            align="end"
            sideOffset={12}
            collisionPadding={16}
          >
            <h2>Build information</h2>
            {!core && (
              <p className="alauda-build-source">
                Web build; Core metadata unavailable.
              </p>
            )}
            <dl>
              {rows
                .filter((row) => row[1])
                .map(([label, value]) => (
                  <div key={label}>
                    <dt>{label}</dt>
                    <dd
                      className={
                        label === "Commit" || label === "Branch"
                          ? "alauda-build-identifier"
                          : undefined
                      }
                    >
                      {label === "Build date" &&
                      value &&
                      !Number.isNaN(new Date(value).getTime()) ? (
                        <time dateTime={value} title={value}>
                          {buildDateFormat.format(new Date(value))} UTC
                        </time>
                      ) : (
                        value
                      )}
                    </dd>
                  </div>
                ))}
            </dl>
            <div className="alauda-build-full">
              <span>Full version</span>
              <code>{view.technical}</code>
            </div>
            <Button size="sm" onClick={() => void copyBuild()}>
              Copy build information
            </Button>
            {copy === "copied" && (
              <p role="status">Build information copied.</p>
            )}
            {copy === "manual" && (
              <Textarea
                aria-label="Build information to copy"
                readOnly
                value={report}
                rows={4}
                onFocus={(event) => event.currentTarget.select()}
              />
            )}
          </Popover.Content>
        </Popover.Portal>
      </Popover.Root>
    </div>
  );
}

function sourceState(build: ApplicationBuild) {
  return build.modified === undefined
    ? undefined
    : build.modified
      ? "Modified"
      : "Clean";
}

const buildDateFormat = new Intl.DateTimeFormat(undefined, {
  dateStyle: "medium",
  timeStyle: "short",
  timeZone: "UTC",
});

function BuildInformationCard({
  name,
  build,
  pending,
}: {
  name: "Core" | "Web";
  build?: ApplicationBuild;
  pending?: boolean;
}) {
  const heading = name + " build information";
  const date = build?.buildDate;
  const dateValue = date ? new Date(date) : undefined;
  const rows: [string, ReactNode][] = build
    ? [
        ["Version", describeBuild(build).product],
        ["Full version", describeBuild(build).technical],
        ["Build type", describeBuild(build).name],
        ["Branch", build.branch],
        ["Build identifier", build.commit],
        ["Release channel", describeBuild(build).channel],
        [
          "Build date",
          date && dateValue && (
            <time dateTime={date} title={date}>
              {Number.isNaN(dateValue.getTime())
                ? date
                : buildDateFormat.format(dateValue) + " UTC"}
            </time>
          ),
        ],
        ["Source state", sourceState(build)],
      ]
    : [];

  return (
    <Card className="settings-card shadow-none" aria-label={heading}>
      <h3>{heading}</h3>
      {build ? (
        <dl>
          {rows
            .filter(([, value]) => value)
            .map(([label, value]) => (
              <div key={label}>
                <dt>{label}</dt>
                <dd>{value}</dd>
              </div>
            ))}
        </dl>
      ) : (
        <p className="settings-supporting">
          {pending
            ? "Loading Core build information\u2026"
            : "Core version information is unavailable."}
        </p>
      )}
    </Card>
  );
}

export function ApplicationInformation() {
  const { core, pending } = useContext(BuildContext);
  const [copy, setCopy] = useState<"copied" | "manual">();
  const rows = [
    ["Application", "Alauda"],
    ["Version", core && describeBuild(core).product],
    ["Full version", core && describeBuild(core).technical],
    ["Build type", core && describeBuild(core).name],
    ["Branch", core?.branch],
    ["Release channel", core && describeBuild(core).channel],
    ["Core build", core?.commit],
    ["Core build date", core?.buildDate],
    ["Core source state", core && sourceState(core)],
    ["Web version", webBuild.version],
    ["Web release channel", describeBuild(webBuild).channel],
    ["Web build type", describeBuild(webBuild).name],
    ["Web branch", webBuild.branch],
    ["Web build", webBuild.commit],
    ["Web build date", webBuild.buildDate],
    ["Web source state", sourceState(webBuild)],
  ].filter((row): row is [string, string] => row[1] !== undefined);
  const report = rows.map(([label, value]) => `${label}: ${value}`).join("\n");

  async function copyBuild() {
    try {
      await navigator.clipboard.writeText(report);
      setCopy("copied");
    } catch {
      setCopy("manual");
    }
  }

  const build = core ?? webBuild;
  const version = describeBuild(build).product
    ? "v" + describeBuild(build).product
    : "Version unavailable";

  return (
    <section
      className="alauda-application-info"
      aria-labelledby="application-info-title"
    >
      <div className="alauda-application-info-heading">
        <div className="alauda-application-identity">
          <span className="alauda-brand-mark" aria-hidden="true">
            A
          </span>
          <div>
            <h2 id="application-info-title">Application information</h2>
            <p className="settings-supporting">
              Alauda {core ? version : "Web build " + version}
              {describeBuild(build).channel &&
                " \u00b7 " + describeBuild(build).channel}
            </p>
          </div>
        </div>
        <Button variant="secondary" size="sm" onClick={() => void copyBuild()}>
          Copy build information
        </Button>
      </div>
      <h2>Build information</h2>
      <div className="alauda-application-build-cards">
        <BuildInformationCard name="Core" build={core} pending={pending} />
        <BuildInformationCard name="Web" build={webBuild} />
      </div>
      {copy === "copied" && <p role="status">Build information copied.</p>}
      {copy === "manual" && (
        <Textarea
          aria-label="Build information to copy"
          readOnly
          rows={4}
          value={report}
          onFocus={(event) => event.currentTarget.select()}
        />
      )}
    </section>
  );
}
