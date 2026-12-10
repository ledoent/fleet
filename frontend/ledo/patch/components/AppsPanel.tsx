import React from "react";
import { Link } from "react-router";

import PATHS from "router/paths";

import { IAppStatus } from "../api";

const baseClass = "ledo-patch-table";

/** Allowlisted apps and the hosts that have them, per Fleet's inventory. */
const AppsPanel = ({ apps }: { apps: IAppStatus[] }): JSX.Element => {
  if (apps.length === 0) {
    return <p>No apps are allowlisted in the policy file.</p>;
  }
  return (
    <div className={`${baseClass}__wrap`}>
      <table className={baseClass}>
        <thead>
          <tr>
            <th>App</th>
            <th>Hosts with it</th>
            <th>Vulnerable</th>
            <th>Signer required</th>
            <th>Skipped while open</th>
          </tr>
        </thead>
        <tbody>
          {apps.map(({ app, hosts }) => {
            const list = hosts ?? [];
            const vulnerable = list.filter((h) => h.cves > 0);
            return (
              <tr key={app.id}>
                <td>
                  {app.name || app.id}
                  <div className={`${baseClass}__sub`}>{app.id}</div>
                </td>
                <td>{list.length}</td>
                <td>
                  {vulnerable.length === 0
                    ? "None"
                    : vulnerable.map((h, i) => (
                        <span key={h.host_id}>
                          {i > 0 && ", "}
                          <Link to={PATHS.HOST_DETAILS(h.host_id)}>
                            {h.name}
                          </Link>{" "}
                          {h.versions.join("/")} ({h.cves} CVEs
                          {h.urgent ? ", urgent" : ""}
                          {h.fixed_in ? `, fixed in ${h.fixed_in}` : ""})
                        </span>
                      ))}
                </td>
                <td>{app.signer === "none" ? "Not checked" : app.signer}</td>
                <td>
                  {app.processes && app.processes.length > 0
                    ? app.processes.join(", ")
                    : "Never"}
                  {app.force_after_days > 0 && (
                    <div className={`${baseClass}__sub`}>
                      Forced after {app.force_after_days} days
                    </div>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
};

export default AppsPanel;
