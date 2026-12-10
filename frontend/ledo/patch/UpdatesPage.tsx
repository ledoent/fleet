import { format, subDays } from "date-fns";
import React, { useEffect, useMemo, useState } from "react";
import { useQuery, useQueryClient } from "react-query";
import { Tab, TabList, TabPanel, Tabs } from "react-tabs";

import Button from "components/buttons/Button";
import DataError from "components/DataError";
import InfoBanner from "components/InfoBanner";
import MainContent from "components/MainContent";
import PageDescription from "components/PageDescription";
import Spinner from "components/Spinner";
import TabNav from "components/TabNav";
import TabText from "components/TabText";
import { notify } from "components/ToastNotification";
import { getErrorReason } from "interfaces/errors";
import Fleet403 from "pages/errors/Fleet403";
import {
  DEFAULT_USE_QUERY_OPTIONS,
  DOCUMENT_TITLE_SUFFIX,
} from "utilities/constants";

import patchAPI, { PatchAction } from "./api";
import ActionModal from "./components/ActionModal";
import AppsPanel from "./components/AppsPanel";
import ConfigPanel from "./components/ConfigPanel";
import HistoryTable from "./components/HistoryTable";
import HostsTable from "./components/HostsTable";
import { downloadCSV, hostsCSVRows, runsCSVRows } from "./csv";
import { ACTION_LABELS } from "./helpers";

const baseClass = "ledo-patch-page";
const KEY = "ledo-patch";

type TabName = "Hosts" | "Apps" | "History" | "Policy";
const TABS: TabName[] = ["Hosts", "Apps", "History", "Policy"];

/** The History export covers a month and a day, so a monthly review that
 * runs a little late still sees the whole month. */
const EXPORT_DAYS = 31;

const BUTTON_ACTIONS: PatchAction[] = [
  "windows-update-now",
  "winget-upgrade",
  "apply-policy",
  "remove-policy",
];

const UpdatesPage = (): JSX.Element => {
  const queryClient = useQueryClient();
  const [tab, setTab] = useState(0);
  const [selected, setSelected] = useState<number[]>([]);
  const [pending, setPending] = useState<PatchAction | null>(null);
  const [isExporting, setIsExporting] = useState(false);

  useEffect(() => {
    document.title = `Updates | ${DOCUMENT_TITLE_SUFFIX}`;
  }, []);

  const me = useQuery([KEY, "me"], patchAPI.me, DEFAULT_USE_QUERY_OPTIONS);
  const canRead = !!me.data?.can_read;
  const canPatch = !!me.data?.can_patch;

  const status = useQuery([KEY, "status"], patchAPI.status, {
    ...DEFAULT_USE_QUERY_OPTIONS,
    enabled: canRead,
    refetchInterval: 60 * 1000,
  });
  const apps = useQuery([KEY, "apps"], patchAPI.apps, {
    ...DEFAULT_USE_QUERY_OPTIONS,
    enabled: canRead && TABS[tab] === "Apps",
  });
  const runs = useQuery([KEY, "runs"], () => patchAPI.runs({ limit: 200 }), {
    ...DEFAULT_USE_QUERY_OPTIONS,
    enabled: canRead && TABS[tab] === "History",
    refetchInterval: 30 * 1000,
  });
  const config = useQuery([KEY, "config"], patchAPI.config, {
    ...DEFAULT_USE_QUERY_OPTIONS,
    enabled: canRead && TABS[tab] === "Policy",
  });

  const hosts = useMemo(() => status.data?.hosts ?? [], [status.data]);
  const selectedHosts = hosts.filter((h) => selected.includes(h.id));
  const allowlist = status.data?.config.config?.apps ?? [];

  // Drop selections for hosts that are no longer listed.
  useEffect(() => {
    setSelected((cur) => cur.filter((id) => hosts.some((h) => h.id === id)));
  }, [hosts]);

  if (me.isLoading) return <Spinner />;
  if (me.isError) return <DataError verticalPaddingSize="pad-xxxlarge" />;
  if (!canRead) {
    return (
      <MainContent className={baseClass}>
        <Fleet403 />
      </MainContent>
    );
  }

  const st = status.data;
  const lockdown = st?.lockdown;
  const leftovers = lockdown
    ? lockdown.saved_scripts +
      lockdown.policies_with_scripts +
      lockdown.software_installers
    : 0;

  const renderBanners = () => (
    <>
      {st?.module_error && (
        <InfoBanner color="red">
          The updates module did not start: {st.module_error}. Fleet itself is
          unaffected, and free-form scripts stay blocked.
        </InfoBanner>
      )}
      {st && !st.config.config && (
        <InfoBanner color="yellow">
          No update policy is loaded
          {st.config.error ? `: ${st.config.error}` : ""}. Nothing is scheduled
          until one is.
        </InfoBanner>
      )}
      {leftovers > 0 && lockdown && (
        <InfoBanner color="yellow">
          This server still holds {lockdown.saved_scripts} saved scripts,{" "}
          {lockdown.policies_with_scripts} policies with scripts and{" "}
          {lockdown.software_installers} software installers. New ones are
          refused, but policy automations can still run the ones that exist.
          Delete them.
        </InfoBanner>
      )}
    </>
  );

  const exportRuns = async () => {
    setIsExporting(true);
    try {
      const since = format(subDays(new Date(), EXPORT_DAYS), "yyyy-MM-dd");
      const res = await patchAPI.runs({ since });
      downloadCSV(
        runsCSVRows(res.runs ?? []),
        `Updates - history since ${since}`
      );
    } catch (e) {
      notify.error(getErrorReason(e) || "Couldn't export the history.", {
        response: e,
      });
    } finally {
      setIsExporting(false);
    }
  };

  const exportButton = (
    label: string,
    onClick: () => void,
    disabled: boolean,
    isLoading = false
  ) => (
    <Button
      variant="secondary"
      size="small"
      icon="download"
      iconPosition="right"
      onClick={onClick}
      disabled={disabled || isLoading}
      isLoading={isLoading}
    >
      {label}
    </Button>
  );

  const renderHosts = () => {
    if (status.isLoading) return <Spinner />;
    if (status.isError) return <DataError />;
    return (
      <>
        <div className={`${baseClass}__actions`}>
          <span className={`${baseClass}__count`}>
            {!canPatch && `${hosts.length} Windows hosts`}
            {canPatch &&
              (selected.length === 0
                ? "Select hosts to act on"
                : `${selected.length} selected`)}
          </span>
          {exportButton(
            "Export CSV",
            () => downloadCSV(hostsCSVRows(hosts), "Updates - hosts"),
            hosts.length === 0
          )}
          {canPatch &&
            BUTTON_ACTIONS.map((a) => (
              <Button
                key={a}
                variant={a === "remove-policy" ? "secondary" : "default"}
                disabled={
                  selected.length === 0 ||
                  (a === "winget-upgrade" && allowlist.length === 0)
                }
                onClick={() => setPending(a)}
              >
                {ACTION_LABELS[a]}
              </Button>
            ))}
        </div>
        {hosts.length === 0 ? (
          <p>No Windows hosts are enrolled.</p>
        ) : (
          <HostsTable
            hosts={hosts}
            selectable={canPatch}
            selected={selected}
            onSelect={setSelected}
          />
        )}
      </>
    );
  };

  const renderTab = (name: TabName) => {
    switch (name) {
      case "Hosts":
        return renderHosts();
      case "Apps":
        if (apps.isLoading) return <Spinner />;
        if (apps.isError) return <DataError />;
        return <AppsPanel apps={apps.data?.apps ?? []} />;
      case "History":
        if (runs.isLoading) return <Spinner />;
        if (runs.isError) return <DataError />;
        return (runs.data?.runs ?? []).length === 0 ? (
          <p>Nothing has run yet.</p>
        ) : (
          <>
            <div className={`${baseClass}__actions`}>
              <span className={`${baseClass}__count`}>
                Latest {runs.data?.runs?.length ?? 0} runs
              </span>
              {exportButton(
                `Export last ${EXPORT_DAYS} days`,
                exportRuns,
                false,
                isExporting
              )}
            </div>
            <HistoryTable runs={runs.data?.runs ?? []} />
          </>
        );
      case "Policy":
        if (config.isLoading) return <Spinner />;
        if (config.isError || !config.data) return <DataError />;
        return <ConfigPanel view={config.data} rings={st?.rings ?? []} />;
      default:
        return null;
    }
  };

  return (
    <MainContent className={baseClass}>
      <div className={`${baseClass}__header`}>
        <h1>Updates</h1>
      </div>
      <PageDescription
        content={
          canPatch
            ? "Windows updates and allowlisted apps, installed through the Fleet agent. Each ring's policy is applied daily; use the buttons to act now."
            : "Windows updates and allowlisted apps on each host. You can view this page; running updates needs an admin or a listed operator."
        }
      />
      {renderBanners()}
      <TabNav>
        <Tabs selectedIndex={tab} onSelect={(i) => setTab(i)}>
          <TabList>
            {TABS.map((t) => (
              <Tab key={t} data-text={t}>
                <TabText>{t}</TabText>
              </Tab>
            ))}
          </TabList>
          {TABS.map((t) => (
            <TabPanel key={t}>{renderTab(t)}</TabPanel>
          ))}
        </Tabs>
      </TabNav>
      {pending && (
        <ActionModal
          action={pending}
          hosts={selectedHosts}
          apps={allowlist}
          onExit={() => setPending(null)}
          onQueued={() => {
            setSelected([]);
            queryClient.invalidateQueries([KEY]);
          }}
        />
      )}
    </MainContent>
  );
};

export default UpdatesPage;
