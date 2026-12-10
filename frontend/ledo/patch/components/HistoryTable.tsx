import React from "react";
import { Link } from "react-router";

import { HumanTimeDiffWithDateTip } from "components/HumanTimeDiffWithDateTip";
import StatusIndicator from "components/StatusIndicator";
import { IIndicatorValue } from "components/StatusIndicator/StatusIndicator";
import PATHS from "router/paths";

import { IRun, RunStatus } from "../api";
import { ACTION_LABELS, runSummary } from "../helpers";

const baseClass = "ledo-patch-table";

const STATUS_INDICATOR: Record<RunStatus, IIndicatorValue> = {
  queued: "indeterminate",
  done: "success",
  failed: "error",
  conflict: "warning",
  cancelled: "indeterminate",
};

const HistoryTable = ({ runs }: { runs: IRun[] }): JSX.Element => (
  <div className={`${baseClass}__wrap`}>
    <table className={baseClass}>
      <thead>
        <tr>
          <th>When</th>
          <th>Host</th>
          <th>Action</th>
          <th>By</th>
          <th>Status</th>
          <th>Result</th>
        </tr>
      </thead>
      <tbody>
        {runs.map((r) => (
          <tr key={r.id}>
            <td>
              <HumanTimeDiffWithDateTip timeString={r.created_at} />
            </td>
            <td>
              <Link to={PATHS.HOST_DETAILS(r.host_id)}>
                {r.hostname || `Host ${r.host_id}`}
              </Link>
            </td>
            <td>{ACTION_LABELS[r.action] ?? r.action}</td>
            <td>{r.source === "schedule" ? "Schedule" : r.requested_by}</td>
            <td>
              <StatusIndicator
                value={r.status}
                indicator={STATUS_INDICATOR[r.status] ?? "indeterminate"}
              />
            </td>
            <td className={`${baseClass}__result`}>
              {runSummary(r)}
              {r.result && (
                <details>
                  <summary>Details</summary>
                  <pre>{JSON.stringify(r.result, null, 2)}</pre>
                  <div className={`${baseClass}__sub`}>
                    Script SHA-256 {r.script_sha256}
                  </div>
                </details>
              )}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  </div>
);

export default HistoryTable;
