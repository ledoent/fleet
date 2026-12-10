import { IHostStatus, IRun } from "./api";
import { hostBlocker, runSummary, windowsVersion } from "./helpers";

const host = (over: Partial<IHostStatus> = {}): IHostStatus => ({
  id: 1,
  name: "PC-1",
  online: true,
  seen_at: null,
  has_agent: true,
  scripts_enabled: true,
  os_version: "Windows 11 Pro 24H2 26100.4061",
  os_cves: 0,
  urgent_count: 0,
  policy: "current",
  queued: [],
  ...over,
});

const run = (over: Partial<IRun> = {}): IRun => ({
  id: 1,
  request_id: 1,
  host_id: 1,
  hostname: "PC-1",
  action: "windows-update-now",
  status: "done",
  exit_code: 0,
  result: null,
  source: "manual",
  requested_by: "admin@example.com",
  params: null,
  script_sha256: "abc",
  execution_id: "e1",
  created_at: "2026-12-10T10:00:00Z",
  updated_at: "2026-12-10T10:05:00Z",
  ...over,
});

describe("hostBlocker", () => {
  it("allows a host with fleetd and scripts on", () => {
    expect(hostBlocker(host())).toBeNull();
  });
  it("explains each reason a host cannot run actions", () => {
    expect(hostBlocker(host({ has_agent: false }))).toMatch(/fleetd/);
    expect(hostBlocker(host({ scripts_enabled: null }))).toMatch(/reported/);
    expect(hostBlocker(host({ scripts_enabled: false }))).toMatch(/off/);
  });
});

describe("windowsVersion", () => {
  it("prefers the build the agent reported", () => {
    expect(
      windowsVersion(
        host({
          report: {
            action: "apply-policy",
            ok: true,
            os: { build: 26100, ubr: 7462, display_version: "24H2" },
          },
        })
      )
    ).toBe("24H2 26100.7462");
  });
  it("falls back to Fleet's OS version", () => {
    expect(windowsVersion(host())).toBe("Windows 11 Pro 24H2 26100.4061");
  });
});

describe("runSummary", () => {
  it("summarises a Windows Update run", () => {
    expect(
      runSummary(
        run({
          result: {
            action: "windows-update-now",
            ok: true,
            found: 3,
            installed: 2,
            failed: 1,
            reboot_required: true,
          },
        })
      )
    ).toBe("Installed 2 of 3 updates, 1 failed, restart pending");
  });

  it("lists each app's outcome", () => {
    expect(
      runSummary(
        run({
          action: "winget-upgrade",
          result: {
            action: "winget-upgrade",
            ok: true,
            apps: [
              { id: "Google.Chrome", status: "upgraded", version: "143.0.1" },
              { id: "7zip.7zip", status: "skipped_running" },
            ],
          },
        })
      )
    ).toBe("Google.Chrome: upgraded 143.0.1; 7zip.7zip: skipped (in use)");
  });

  it("puts conflicts and errors first", () => {
    expect(
      runSummary(
        run({
          action: "apply-policy",
          status: "conflict",
          exit_code: 3,
          result: {
            action: "apply-policy",
            ok: false,
            conflicts: ["WUServer is set: this PC gets updates from WSUS"],
          },
        })
      )
    ).toBe("Changed nothing: WUServer is set: this PC gets updates from WSUS");
    expect(
      runSummary(
        run({
          status: "failed",
          result: { action: "x", ok: false, error: "boom" },
        })
      )
    ).toBe("boom");
  });

  it("describes runs that have not finished", () => {
    expect(runSummary(run({ status: "queued", result: null }))).toBe(
      "Waiting for the host"
    );
  });
});
