import React from "react";

import { IConfigView, IRingSummary } from "../api";

const baseClass = "ledo-patch-config";
const tableClass = "ledo-patch-table";

const pad = (n: number) => `${n}`.padStart(2, "0");

interface IConfigPanelProps {
  view: IConfigView;
  rings: IRingSummary[];
}

/** The policy file as the server read it. Read-only: changes go through the
 * file itself, so they are reviewed and versioned. */
const ConfigPanel = ({ view, rings }: IConfigPanelProps): JSX.Element => {
  const cfg = view.config;
  return (
    <div className={baseClass}>
      <p>
        Read from <code>{view.path || "(no file)"}</code>
        {view.sha256 && (
          <>
            {" "}
            (SHA-256 <code>{view.sha256.slice(0, 16)}</code>)
          </>
        )}
        . To change it, edit that file and redeploy; the server picks up the
        change within a minute.
      </p>
      {view.error && <p className={`${baseClass}__error`}>{view.error}</p>}
      {cfg && (
        <>
          <dl className={`${baseClass}__facts`}>
            <dt>Working hours</dt>
            <dd>
              {`${pad(cfg.active_hours.start)}:00 to ${pad(
                cfg.active_hours.end
              )}:00`}
              , each device&apos;s local time
            </dd>
            <dt>Browser restarts</dt>
            <dd>
              {cfg.browsers.relaunch_period_hours > 0
                ? `Chrome and Edge must restart within ${
                    cfg.browsers.relaunch_period_hours
                  } hours of an update${
                    cfg.browsers.relaunch_window_start
                      ? `, forced only from ${cfg.browsers.relaunch_window_start} for ${cfg.browsers.relaunch_window_hours} hours`
                      : ""
                  }`
                : "Not managed"}
            </dd>
            <dt>Windows release</dt>
            <dd>
              {cfg.target_release
                ? `${cfg.target_release.product} ${cfg.target_release.version}`
                : "Not pinned"}
            </dd>
            <dt>Operators</dt>
            <dd>
              {cfg.operators && cfg.operators.length > 0
                ? cfg.operators.join(", ")
                : "Global admins only"}
            </dd>
          </dl>

          <h3>Rings</h3>
          <div className={`${tableClass}__wrap`}>
            <table className={tableClass}>
              <thead>
                <tr>
                  <th>Ring</th>
                  <th>Label</th>
                  <th>Mode</th>
                  <th>Deferral</th>
                  <th>Deadline</th>
                  <th>Grace</th>
                  <th>Apps</th>
                  <th>Hosts</th>
                </tr>
              </thead>
              <tbody>
                {rings.map((r) => (
                  <tr key={r.name}>
                    <td>{r.name}</td>
                    <td>
                      {r.label}
                      {!r.label_exists && (
                        <div className={`${baseClass}__error`}>
                          No such label in Fleet
                        </div>
                      )}
                    </td>
                    <td>{r.mode === "notify" ? "Notify only" : "Deadline"}</td>
                    <td>
                      {r.mode === "deadline"
                        ? `${r.defer_quality_days} days`
                        : "None"}
                    </td>
                    <td>
                      {r.mode === "deadline"
                        ? `${r.deadline_days} days`
                        : "None"}
                    </td>
                    <td>
                      {r.mode === "deadline" ? `${r.grace_days} days` : "None"}
                    </td>
                    <td>
                      {(r.apps ?? r.mode === "deadline") ? "Daily" : "Off"}
                    </td>
                    <td>{r.hosts}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <h3>Registry values each ring gets</h3>
          {(view.preview ?? []).map((p) => (
            <details key={p.ring} className={`${baseClass}__preview`}>
              <summary>
                {p.ring} (policy {p.hash})
              </summary>
              <pre>
                {p.values
                  .map((v) => `HKLM\\${v.key}\\${v.name} = ${v.data}`)
                  .join("\n")}
              </pre>
            </details>
          ))}
        </>
      )}
    </div>
  );
};

export default ConfigPanel;
