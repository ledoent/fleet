import FileSaver from "file-saver";

import convertToCSV from "utilities/convert_to_csv";
import { generateCSVFilename } from "utilities/generate_csv";

import { IHostStatus, IRun } from "./api";
import {
  ACTION_LABELS,
  POLICY_LABELS,
  hostBlocker,
  runSummary,
  windowsVersion,
} from "./helpers";

type Cell = string | number | boolean;
type CSVRow = Record<string, Cell>;

/**
 * A spreadsheet treats a cell starting with = + - @ (or a tab or carriage
 * return) as a formula. Host names and results come from the hosts, so they
 * are prefixed with an apostrophe to stay text.
 */
export const csvSafe = (value: unknown): Cell => {
  if (value === null || value === undefined) return "";
  if (typeof value === "number" || typeof value === "boolean") return value;
  const s = typeof value === "string" ? value : JSON.stringify(value);
  return /^[=+\-@\t\r]/.test(s) ? `'${s}` : s;
};

const row = (cells: Record<string, unknown>): CSVRow =>
  Object.keys(cells).reduce<CSVRow>((out, k) => {
    out[k] = csvSafe(cells[k]);
    return out;
  }, {});

/** One row per Windows host: its ring, build, exposure and policy state. */
export const hostsCSVRows = (hosts: IHostStatus[]): CSVRow[] =>
  hosts.map((h) =>
    row({
      host_id: h.id,
      host: h.name,
      ring: h.ring ?? "",
      other_rings: (h.other_rings ?? []).join("; "),
      online: h.online,
      last_seen: h.seen_at ?? "",
      windows: windowsVersion(h),
      os_version: h.os_version,
      os_cves: h.os_cves,
      fixed_in: h.os_fixed_in ?? "",
      urgent_cves: (h.urgent ?? []).map((u) => u.cve).join("; "),
      policy: POLICY_LABELS[h.policy] ?? h.policy,
      pending_reboot: h.report?.pending_reboot ?? "",
      last_install_success: h.report?.last_install_success ?? "",
      reported_at: h.reported_at ?? "",
      can_run_actions: hostBlocker(h) ?? "yes",
    })
  );

/** One row per run, with who asked and the hash of the exact script. */
export const runsCSVRows = (runs: IRun[]): CSVRow[] =>
  runs.map((r) =>
    row({
      run_id: r.id,
      request_id: r.request_id,
      created_at: r.created_at,
      finished_at: r.status === "queued" ? "" : r.updated_at,
      host_id: r.host_id,
      host: r.hostname,
      action: ACTION_LABELS[r.action] ?? r.action,
      requested_by: r.source === "schedule" ? "Schedule" : r.requested_by,
      status: r.status,
      exit_code: r.exit_code ?? "",
      summary: runSummary(r),
      script_sha256: r.script_sha256,
      execution_id: r.execution_id,
    })
  );

export const downloadCSV = (rows: CSVRow[], descriptor: string): void => {
  const text = rows.length > 0 ? convertToCSV({ objArray: rows }) : "no rows\n";
  FileSaver.saveAs(
    new global.window.File([text], generateCSVFilename(descriptor), {
      type: "text/csv",
    })
  );
};
