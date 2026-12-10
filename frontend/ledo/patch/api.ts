// Client for the ledo/patch API (server: ledo/patch/api.go). The shapes here
// mirror the Go JSON tags; keep them in step.
import sendRequest from "services";
import { buildQueryStringFromParams } from "utilities/url";

const BASE = "/latest/fleet/ledo/patch";

export type PatchAction =
  | "windows-update-now"
  | "winget-upgrade"
  | "apply-policy"
  | "remove-policy";

export type PolicyState =
  | "none"
  | "not_applied"
  | "current"
  | "outdated"
  | "conflict";

export type RunStatus = "queued" | "done" | "failed" | "conflict" | "cancelled";

export interface IPatchMe {
  can_read: boolean;
  can_patch: boolean;
  configured: boolean;
}

export interface IKevEntry {
  date_added: string;
  due_date: string;
  product: string;
}

export interface IUrgency {
  cve: string;
  kev?: IKevEntry;
  epss?: number;
}

export interface IOSInfo {
  build: number;
  ubr: number;
  display_version?: string;
}

export interface IUpdateResult {
  title: string;
  kb?: string;
  result: string;
  hresult?: string;
}

export type AppResultStatus =
  | "upgraded"
  | "current"
  | "not_installed"
  | "skipped_running"
  | "skipped_scope"
  | "refused_signer"
  | "failed";

export interface IAppResult {
  id: string;
  status: AppResultStatus;
  version?: string;
  detail?: string;
}

/** The LEDOPATCH: line an action script prints last. */
export interface IPatchReport {
  action: string;
  ok: boolean;
  error?: string;
  os?: IOSInfo;
  pending_reboot?: boolean;
  last_install_success?: string;
  last_search_success?: string;
  winget?: boolean;
  policy_hash?: string;
  changed?: number;
  removed?: number;
  conflicts?: string[];
  kept?: string[];
  found?: number;
  installed?: number;
  failed?: number;
  reboot_required?: boolean;
  reboot_scheduled?: boolean;
  updates?: IUpdateResult[];
  apps?: IAppResult[];
}

export interface IHostStatus {
  id: number;
  name: string;
  online: boolean;
  seen_at: string | null;
  has_agent: boolean;
  scripts_enabled: boolean | null;
  ring?: string;
  other_rings?: string[];
  os_version: string;
  os_cves: number;
  os_fixed_in?: string;
  urgent_count: number;
  urgent?: IUrgency[];
  policy: PolicyState;
  report?: IPatchReport;
  reported_at?: string;
  queued: PatchAction[] | null;
}

export interface IRing {
  name: string;
  label: string;
  mode: "deadline" | "notify";
  defer_quality_days: number;
  deadline_days: number;
  grace_days: number;
  apps?: boolean;
}

export interface IRingSummary extends IRing {
  label_exists: boolean;
  hosts: number;
}

export interface IPatchApp {
  id: string;
  name: string;
  signer: string;
  processes: string[] | null;
  force_after_days: number;
}

export interface IPatchConfig {
  operators: string[] | null;
  active_hours: { start: number; end: number };
  browsers: {
    relaunch_period_hours: number;
    relaunch_window_start: string;
    relaunch_window_hours: number;
  };
  target_release?: { product: string; version: string };
  rings: IRing[];
  apps: IPatchApp[] | null;
}

export interface ILoadedConfig {
  config?: IPatchConfig;
  path: string;
  sha256?: string;
  error?: string;
}

export interface ILockdownCounts {
  saved_scripts: number;
  policies_with_scripts: number;
  software_installers: number;
}

export interface IPatchStatus {
  config: ILoadedConfig;
  module_error?: string;
  lockdown: ILockdownCounts;
  rings: IRingSummary[] | null;
  hosts: IHostStatus[] | null;
  generated_at: string;
}

export interface IAppHost {
  host_id: number;
  name: string;
  versions: string[];
  cves: number;
  fixed_in?: string;
  urgent: boolean;
}

export interface IAppStatus {
  app: IPatchApp;
  hosts: IAppHost[] | null;
}

export interface IRun {
  id: number;
  request_id: number;
  host_id: number;
  hostname: string;
  action: PatchAction;
  status: RunStatus;
  exit_code: number | null;
  result: (IPatchReport & { output_tail?: string }) | null;
  source: "manual" | "schedule";
  requested_by: string;
  params: Record<string, unknown> | null;
  script_sha256: string;
  execution_id: string;
  created_at: string;
  updated_at: string;
}

export interface IRegValue {
  key: string;
  name: string;
  type: "dword" | "string";
  data: string;
}

export interface IConfigView extends ILoadedConfig {
  preview: { ring: string; hash: string; values: IRegValue[] }[] | null;
}

export interface IActionRequest {
  action: PatchAction;
  host_ids: number[];
  reboot?: "later" | "now";
  apps?: string[];
  force?: boolean;
}

export interface IActionResponse {
  request_id?: number;
  queued: { host_id: number; execution_id: string }[] | null;
  skipped: { host_id: number; reason: string }[] | null;
}

export interface IRunsParams {
  host_id?: number;
  source?: "manual" | "schedule";
  /** YYYY-MM-DD (UTC): runs created since then, up to 20,000. For exports. */
  since?: string;
  limit?: number;
}

export default {
  me: (): Promise<IPatchMe> => sendRequest("GET", `${BASE}/me`),
  status: (): Promise<IPatchStatus> => sendRequest("GET", `${BASE}/status`),
  apps: (): Promise<{ apps: IAppStatus[] | null }> =>
    sendRequest("GET", `${BASE}/apps`),
  runs: (params: IRunsParams = {}): Promise<{ runs: IRun[] | null }> => {
    const qs = buildQueryStringFromParams({ ...params });
    return sendRequest("GET", `${BASE}/runs${qs ? `?${qs}` : ""}`);
  },
  config: (): Promise<IConfigView> => sendRequest("GET", `${BASE}/config`),
  queue: (req: IActionRequest): Promise<IActionResponse> =>
    sendRequest("POST", `${BASE}/actions`, req),
};
