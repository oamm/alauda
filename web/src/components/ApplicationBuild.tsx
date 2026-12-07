import { Info } from "lucide-react";
import {
  createContext,
  useContext,
  useEffect,
  useState,
  type ReactNode,
} from "react";
import { getCoreBuild, type ApplicationBuild } from "../api";
import { Button, Card, Textarea, Tooltip } from "./ui";
import "./application-build.css";

declare const __ALAUDA_WEB_BUILD__: ApplicationBuild;
export const webBuild = __ALAUDA_WEB_BUILD__;

type BuildState = { core?: ApplicationBuild; pending?: boolean };
const BuildContext = createContext<BuildState>({});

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

export function SidebarApplicationBuild() {
  const { core } = useContext(BuildContext);
  const build = core ?? webBuild;
  const version = build.version === "dev" ? "dev" : `v${build.version}`;
  const heading = `${core ? "" : "Web "}${version}`;
  const label = [
    heading,
    build.channel && channels[build.channel],
    build.commit && `Build ${build.commit}`,
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <div className="alauda-sidebar-build">
      <div
        className="alauda-sidebar-build-text"
        role="group"
        aria-label="Application version"
      >
        <div className="alauda-sidebar-build-heading">
          <span title={heading}>{heading}</span>
          {build.channel === "development" && (
            <abbr
              className="alauda-build-badge"
              data-channel="development"
              title="Development"
            >
              DEV
            </abbr>
          )}
          {build.channel === "prerelease" && (
            <span className="alauda-build-badge" data-channel="prerelease">
              Prerelease
            </span>
          )}
        </div>
        {build.commit && (
          <span className="alauda-sidebar-build-id">Build: {build.commit}</span>
        )}
      </div>
      <div className="alauda-sidebar-build-compact">
        <Tooltip side="right" label={label}>
          <span
            className="alauda-nav-item"
            role="img"
            tabIndex={0}
            aria-label={`Application version, ${label}`}
          >
            <Info size={16} aria-hidden="true" />
          </span>
        </Tooltip>
      </div>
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
        ["Version", build.version],
        ["Build identifier", build.commit],
        ["Release channel", build.channel && channels[build.channel]],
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
    ["Version", core?.version],
    ["Release channel", core?.channel && channels[core.channel]],
    ["Core build", core?.commit],
    ["Core build date", core?.buildDate],
    ["Core source state", core && sourceState(core)],
    ["Web version", webBuild.version],
    ["Web release channel", webBuild.channel && channels[webBuild.channel]],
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
  const version = build.version === "dev" ? "dev" : "v" + build.version;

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
              {build.channel && " \u00b7 " + channels[build.channel]}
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
