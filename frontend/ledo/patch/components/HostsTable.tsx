import React from "react";
import { Link } from "react-router";

import Checkbox from "components/forms/fields/Checkbox";
import { HumanTimeDiffWithDateTip } from "components/HumanTimeDiffWithDateTip";
import StatusIndicator from "components/StatusIndicator";
import { IIndicatorValue } from "components/StatusIndicator/StatusIndicator";
import TooltipWrapper from "components/TooltipWrapper";
import PATHS from "router/paths";

import { IHostStatus, PolicyState } from "../api";
import {
  ACTION_LABELS,
  formatEpss,
  hostBlocker,
  POLICY_LABELS,
  windowsVersion,
} from "../helpers";

const baseClass = "ledo-patch-table";

const POLICY_INDICATOR: Record<PolicyState, IIndicatorValue> = {
  none: "indeterminate",
  not_applied: "warning",
  current: "success",
  outdated: "warning",
  conflict: "error",
};

interface IHostsTableProps {
  hosts: IHostStatus[];
  /** Selection is shown only to users who may run actions. */
  selectable: boolean;
  selected: number[];
  onSelect: (ids: number[]) => void;
}

const Urgent = ({ host }: { host: IHostStatus }) => {
  if (host.urgent_count === 0) return null;
  const tip = (
    <ul className={`${baseClass}__tip-list`}>
      {(host.urgent ?? []).map((u) => (
        <li key={u.cve}>
          {u.cve}
          {u.kev ? ` known exploited, fix by ${u.kev.due_date}` : ""}
          {u.epss !== undefined ? ` EPSS ${formatEpss(u.epss)}` : ""}
        </li>
      ))}
      {host.urgent_count > (host.urgent?.length ?? 0) && (
        <li>and {host.urgent_count - (host.urgent?.length ?? 0)} more</li>
      )}
    </ul>
  );
  return (
    <TooltipWrapper tipContent={tip} position="top">
      <span className={`${baseClass}__urgent`}>{host.urgent_count} urgent</span>
    </TooltipWrapper>
  );
};

const HostsTable = ({
  hosts,
  selectable,
  selected,
  onSelect,
}: IHostsTableProps): JSX.Element => {
  const eligible = hosts.filter((h) => !hostBlocker(h)).map((h) => h.id);
  const allSelected =
    eligible.length > 0 && eligible.every((id) => selected.includes(id));
  const someSelected = selected.length > 0 && !allSelected;

  const toggle = (id: number, on: boolean) =>
    onSelect(on ? [...selected, id] : selected.filter((s) => s !== id));

  return (
    <div className={`${baseClass}__wrap`}>
      <table className={baseClass}>
        <thead>
          <tr>
            {selectable && (
              <th className={`${baseClass}__select`}>
                <Checkbox
                  name="ledo-patch-select-all"
                  ariaLabel="Select all hosts that can run actions"
                  value={allSelected}
                  indeterminate={someSelected}
                  disabled={eligible.length === 0}
                  onChange={() => onSelect(allSelected ? [] : eligible)}
                />
              </th>
            )}
            <th>Host</th>
            <th>Ring</th>
            <th>Agent</th>
            <th>Windows</th>
            <th>Missing fixes</th>
            <th>Policy</th>
            <th>Restart</th>
            <th>Last report</th>
          </tr>
        </thead>
        <tbody>
          {hosts.map((h) => {
            const blocker = hostBlocker(h);
            return (
              <tr key={h.id}>
                {selectable && (
                  <td className={`${baseClass}__select`}>
                    <TooltipWrapper
                      tipContent={blocker}
                      disableTooltip={!blocker}
                      underline={false}
                    >
                      <Checkbox
                        name={`ledo-patch-host-${h.id}`}
                        ariaLabel={`Select ${h.name}`}
                        value={selected.includes(h.id)}
                        disabled={!!blocker}
                        onChange={(on: boolean) => toggle(h.id, on)}
                      />
                    </TooltipWrapper>
                  </td>
                )}
                <td>
                  <Link to={PATHS.HOST_DETAILS(h.id)}>{h.name}</Link>
                  {h.queued && h.queued.length > 0 && (
                    <div className={`${baseClass}__sub`}>
                      Waiting:{" "}
                      {h.queued.map((a) => ACTION_LABELS[a]).join(", ")}
                    </div>
                  )}
                </td>
                <td>
                  {h.ring || "None"}
                  {h.other_rings && h.other_rings.length > 0 && (
                    <div className={`${baseClass}__sub`}>
                      Also labelled {h.other_rings.join(", ")}
                    </div>
                  )}
                </td>
                <td>
                  <StatusIndicator
                    value={h.online ? "Online" : "Offline"}
                    indicator={h.online ? "success" : "indeterminate"}
                  />
                  {blocker && (
                    <div className={`${baseClass}__sub`}>{blocker}</div>
                  )}
                </td>
                <td>{windowsVersion(h)}</td>
                <td>
                  {h.os_cves > 0 ? `${h.os_cves} CVEs` : "None known"}
                  {h.os_fixed_in && (
                    <div className={`${baseClass}__sub`}>
                      Fixed in {h.os_fixed_in}
                    </div>
                  )}
                  <Urgent host={h} />
                </td>
                <td>
                  <StatusIndicator
                    value={POLICY_LABELS[h.policy]}
                    indicator={POLICY_INDICATOR[h.policy]}
                    tooltip={
                      h.policy === "conflict" && h.report?.conflicts
                        ? { tooltipText: h.report.conflicts.join("; ") }
                        : undefined
                    }
                  />
                </td>
                <td>{h.report?.pending_reboot ? "Pending" : "None"}</td>
                <td>
                  {h.reported_at ? (
                    <HumanTimeDiffWithDateTip timeString={h.reported_at} />
                  ) : (
                    "Never"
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

export default HostsTable;
