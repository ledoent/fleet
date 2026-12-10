import { screen, waitFor } from "@testing-library/react";
import FileSaver from "file-saver";
import { http, HttpResponse } from "msw";
import React from "react";

import mockServer from "test/mock-server";
import { baseUrl, createCustomRenderer } from "test/test-utils";

import { IHostStatus, IPatchMe, IPatchStatus, IRun } from "./api";
import UpdatesPage from "./UpdatesPage";

jest.mock("file-saver");

const run: IRun = {
  id: 9,
  request_id: 4,
  host_id: 1,
  hostname: "=PC-1",
  action: "windows-update-now",
  status: "done",
  exit_code: 0,
  result: { action: "windows-update-now", ok: true, found: 2, installed: 2 },
  source: "manual",
  requested_by: "admin@example.com",
  params: null,
  script_sha256: "a".repeat(64),
  execution_id: "e9",
  created_at: "2026-12-10T10:00:00Z",
  updated_at: "2026-12-10T10:20:00Z",
};

const host = (over: Partial<IHostStatus>): IHostStatus => ({
  id: 1,
  name: "PC-1",
  online: true,
  seen_at: "2026-12-10T10:00:00Z",
  has_agent: true,
  scripts_enabled: true,
  ring: "pilot",
  os_version: "Windows 11 Pro 24H2 26100.4061",
  os_cves: 12,
  os_fixed_in: "26100.7462",
  urgent_count: 0,
  policy: "current",
  queued: [],
  ...over,
});

const status: IPatchStatus = {
  config: {
    path: "/etc/fleet/patch-policy.yaml",
    sha256: "0123456789abcdef0123",
    config: {
      operators: [],
      active_hours: { start: 7, end: 19 },
      browsers: {
        relaunch_period_hours: 72,
        relaunch_window_start: "20:00",
        relaunch_window_hours: 8,
      },
      rings: [],
      apps: [
        {
          id: "Google.Chrome",
          name: "Google Chrome",
          signer: "Google LLC",
          processes: ["chrome"],
          force_after_days: 3,
        },
      ],
    },
  },
  lockdown: {
    saved_scripts: 0,
    policies_with_scripts: 0,
    software_installers: 0,
  },
  rings: [],
  hosts: [
    host({ id: 1, name: "PC-1" }),
    host({ id: 2, name: "PC-2", scripts_enabled: false }),
  ],
  generated_at: "2026-12-10T10:00:00Z",
};

const serve = (
  me: IPatchMe,
  onAction?: (body: unknown) => void,
  onRuns?: (url: URL) => void
) =>
  mockServer.use(
    http.get(baseUrl("/ledo/patch/me"), () => HttpResponse.json(me)),
    http.get(baseUrl("/ledo/patch/status"), () => HttpResponse.json(status)),
    http.get(baseUrl("/ledo/patch/runs"), ({ request }) => {
      onRuns?.(new URL(request.url));
      return HttpResponse.json({ runs: [run] });
    }),
    http.post(baseUrl("/ledo/patch/actions"), async ({ request }) => {
      onAction?.(await request.json());
      return HttpResponse.json({
        request_id: 7,
        queued: [{ host_id: 1, execution_id: "e1" }],
        skipped: [],
      });
    })
  );

const render = createCustomRenderer({ withBackendMock: true });

describe("UpdatesPage", () => {
  it("denies users without a global role", async () => {
    serve({ can_read: false, can_patch: false, configured: true });
    render(<UpdatesPage />);
    expect(await screen.findByText("403")).toBeInTheDocument();
  });

  it("shows hosts read-only to a user who cannot patch", async () => {
    serve({ can_read: true, can_patch: false, configured: true });
    render(<UpdatesPage />);
    expect(await screen.findByText("PC-1")).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Update Windows now" })
    ).not.toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
  });

  it("will not select a host whose agent has scripts off", async () => {
    serve({ can_read: true, can_patch: true, configured: true });
    render(<UpdatesPage />);
    const off = await screen.findByRole("checkbox", { name: "Select PC-2" });
    expect(off).toHaveAttribute("aria-disabled", "true");
  });

  it("queues Windows Update on the selected host after confirmation", async () => {
    const bodies: unknown[] = [];
    serve({ can_read: true, can_patch: true, configured: true }, (b) =>
      bodies.push(b)
    );
    const { user } = render(<UpdatesPage />);

    await user.click(
      await screen.findByRole("checkbox", { name: "Select PC-1" })
    );
    await user.click(
      screen.getByRole("button", { name: "Update Windows now" })
    );

    // The confirmation names the host before anything is sent.
    const queue = await screen.findByRole("button", {
      name: "Queue on 1 host",
    });
    expect(screen.getAllByText("PC-1").length).toBeGreaterThan(1);
    expect(bodies).toHaveLength(0);

    await user.click(queue);
    await waitFor(() => expect(bodies).toHaveLength(1));
    expect(bodies[0]).toEqual({
      action: "windows-update-now",
      host_ids: [1],
      reboot: "later",
    });
  });

  it("exports the hosts list for a user who cannot patch", async () => {
    serve({ can_read: true, can_patch: false, configured: true });
    const { user } = render(<UpdatesPage />);
    expect(await screen.findByText("2 Windows hosts")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Export CSV" }));
    expect(FileSaver.saveAs).toHaveBeenCalledTimes(1);
    const file = ((FileSaver.saveAs as unknown) as jest.Mock).mock
      .calls[0][0] as File;
    expect(file.name).toMatch(/^Updates - hosts/);
  });

  it("exports a month of history, asking the server for runs since then", async () => {
    const urls: URL[] = [];
    serve(
      { can_read: true, can_patch: true, configured: true },
      undefined,
      (u) => urls.push(u)
    );
    const { user } = render(<UpdatesPage />);
    await user.click(await screen.findByRole("tab", { name: "History" }));
    await user.click(
      await screen.findByRole("button", { name: "Export last 31 days" })
    );
    await waitFor(() => expect(FileSaver.saveAs).toHaveBeenCalled());
    const exportCall = urls.find((u) => u.searchParams.has("since"));
    expect(exportCall?.searchParams.get("since")).toMatch(
      /^\d{4}-\d{2}-\d{2}$/
    );
    expect(exportCall?.searchParams.has("limit")).toBe(false);
  });
});
