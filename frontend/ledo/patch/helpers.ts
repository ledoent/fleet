import {
  AppResultStatus,
  IHostStatus,
  IRun,
  PatchAction,
  PolicyState,
} from "./api";

export const ACTION_LABELS: Record<PatchAction, string> = {
  "windows-update-now": "Update Windows now",
  "winget-upgrade": "Update apps now",
  "apply-policy": "Apply update policy",
  "remove-policy": "Remove update policy",
};

export const POLICY_LABELS: Record<PolicyState, string> = {
  none: "No ring",
  not_applied: "Not applied",
  current: "Current",
  outdated: "Outdated",
  conflict: "Conflict",
};

export const APP_STATUS_LABELS: Record<AppResultStatus, string> = {
  upgraded: "upgraded",
  current: "up to date",
  not_installed: "not installed",
  skipped_running: "skipped (in use)",
  skipped_scope: "skipped (user install)",
  refused_signer: "refused (signer)",
  failed: "failed",
};

/**
 * Why an action cannot be queued on a host, or null if it can. The server
 * makes the same checks and is the authority; this only saves a round trip
 * and explains a disabled checkbox.
 */
export const hostBlocker = (h: IHostStatus): string | null => {
  if (!h.has_agent) return "No fleetd agent";
  if (h.scripts_enabled === null) return "Agent has not reported scripts";
  if (!h.scripts_enabled) return "Scripts are off in the agent";
  return null;
};

export const windowsVersion = (h: IHostStatus): string => {
  const os = h.report?.os;
  if (os && os.build > 0) {
    const name = os.display_version ? `${os.display_version} ` : "";
    return `${name}${os.build}.${os.ubr}`;
  }
  return h.os_version || "Unknown";
};

const plural = (n: number, one: string, many = `${one}s`) =>
  `${n} ${n === 1 ? one : many}`;

/** One line describing what a run did, for the history table. */
export const runSummary = (run: IRun): string => {
  if (run.status === "queued") return "Waiting for the host";
  if (run.status === "cancelled") return "Cancelled before it ran";
  const r = run.result;
  if (!r) return run.exit_code === null ? "" : `Exit code ${run.exit_code}`;
  if (r.error) return r.error;
  if (r.conflicts && r.conflicts.length > 0) {
    return `Changed nothing: ${r.conflicts.join("; ")}`;
  }
  switch (run.action) {
    case "windows-update-now": {
      const found = r.found ?? 0;
      if (found === 0) return "No updates needed";
      let s = `Installed ${r.installed ?? 0} of ${plural(found, "update")}`;
      if (r.failed) s += `, ${r.failed} failed`;
      if (r.reboot_scheduled) s += ", restart in 5 minutes";
      else if (r.reboot_required) s += ", restart pending";
      return s;
    }
    case "winget-upgrade": {
      const apps = r.apps ?? [];
      if (apps.length === 0) return "No apps checked";
      return apps
        .map((a) => {
          const v = a.version ? ` ${a.version}` : "";
          return `${a.id}: ${APP_STATUS_LABELS[a.status] ?? a.status}${v}`;
        })
        .join("; ");
    }
    case "apply-policy":
      return `${plural(r.changed ?? 0, "value")} set, ${
        r.removed ?? 0
      } removed`;
    case "remove-policy": {
      const kept = r.kept?.length ?? 0;
      return kept > 0
        ? `Removed; kept ${plural(kept, "value")} changed by someone else`
        : "Removed";
    }
    default:
      return r.ok ? "Done" : "Failed";
  }
};

export const formatEpss = (epss?: number): string =>
  epss === undefined ? "" : `${(epss * 100).toFixed(1)}%`;
