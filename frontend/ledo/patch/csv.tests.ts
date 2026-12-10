import { IHostStatus, IRun } from "./api";
import { csvSafe, hostsCSVRows, runsCSVRows } from "./csv";

describe("csvSafe", () => {
  it("keeps cells that a spreadsheet would run as formulas as text", () => {
    expect(csvSafe("=HYPERLINK(1)")).toBe("'=HYPERLINK(1)");
    expect(csvSafe("+1")).toBe("'+1");
    expect(csvSafe("-1")).toBe("'-1");
    expect(csvSafe("@SUM(A1)")).toBe("'@SUM(A1)");
    expect(csvSafe("PC-1")).toBe("PC-1");
  });

  it("leaves numbers and booleans alone and blanks missing values", () => {
    expect(csvSafe(-3)).toBe(-3);
    expect(csvSafe(false)).toBe(false);
    expect(csvSafe(undefined)).toBe("");
    expect(csvSafe(null)).toBe("");
  });
});

describe("hostsCSVRows", () => {
  const h: IHostStatus = {
    id: 3,
    name: "PC-3",
    online: false,
    seen_at: null,
    has_agent: true,
    scripts_enabled: false,
    ring: "field",
    other_rings: ["broad"],
    os_version: "Windows 11 Pro 24H2 26100.4061",
    os_cves: 4,
    os_fixed_in: "26100.7462",
    urgent_count: 1,
    urgent: [{ cve: "CVE-2026-1" }],
    policy: "outdated",
    report: {
      action: "apply-policy",
      ok: true,
      os: { build: 26100, ubr: 4061, display_version: "24H2" },
      pending_reboot: true,
    },
    queued: null,
  };

  it("flattens a host into one row a reviewer can read", () => {
    const [row] = hostsCSVRows([h]);
    expect(row).toMatchObject({
      host: "PC-3",
      ring: "field",
      other_rings: "broad",
      windows: "24H2 26100.4061",
      fixed_in: "26100.7462",
      urgent_cves: "CVE-2026-1",
      policy: "Outdated",
      pending_reboot: true,
      last_seen: "",
      can_run_actions: "Scripts are off in the agent",
    });
  });
});

describe("runsCSVRows", () => {
  it("names who asked and leaves the finish time empty while queued", () => {
    const base: IRun = {
      id: 1,
      request_id: 1,
      host_id: 3,
      hostname: "PC-3",
      action: "winget-upgrade",
      status: "queued",
      exit_code: null,
      result: null,
      source: "schedule",
      requested_by: "",
      params: null,
      script_sha256: "b".repeat(64),
      execution_id: "e1",
      created_at: "2026-12-10T10:00:00Z",
      updated_at: "2026-12-10T10:00:00Z",
    };
    const [row] = runsCSVRows([base]);
    expect(row).toMatchObject({
      action: "Update apps now",
      requested_by: "Schedule",
      finished_at: "",
      exit_code: "",
      summary: "Waiting for the host",
    });
  });
});
