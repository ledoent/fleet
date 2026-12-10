import React, { useState } from "react";

import Button from "components/buttons/Button";
import Checkbox from "components/forms/fields/Checkbox";
import Radio from "components/forms/fields/Radio";
import Modal from "components/Modal";
import ModalFooter from "components/ModalFooter";
import { notify } from "components/ToastNotification";
import { getErrorReason } from "interfaces/errors";

import patchAPI, {
  IActionResponse,
  IHostStatus,
  IPatchApp,
  PatchAction,
} from "../api";
import { ACTION_LABELS } from "../helpers";

const baseClass = "ledo-patch-action-modal";

const DESCRIPTIONS: Record<PatchAction, string> = {
  "windows-update-now":
    "Searches Windows Update, then downloads and installs every pending update. It can take up to an hour on each host.",
  "winget-upgrade":
    "Upgrades the chosen allowlisted apps with winget, after checking each installer's signer. Apps that are not installed are left alone.",
  "apply-policy":
    "Writes the Windows Update and browser policy for each host's ring. Hosts that get updates from WSUS or another policy are left unchanged and reported as a conflict.",
  "remove-policy":
    "Deletes the policy values this tool wrote, and nothing else. Windows falls back to its own defaults or to any other policy source.",
};

interface IActionModalProps {
  action: PatchAction;
  hosts: IHostStatus[];
  apps: IPatchApp[];
  onExit: () => void;
  onQueued: () => void;
}

const ActionModal = ({
  action,
  hosts,
  apps,
  onExit,
  onQueued,
}: IActionModalProps): JSX.Element => {
  const [reboot, setReboot] = useState<"later" | "now">("later");
  const [chosenApps, setChosenApps] = useState<string[]>(apps.map((a) => a.id));
  const [force, setForce] = useState(false);
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [result, setResult] = useState<IActionResponse | null>(null);

  const names = new Map(hosts.map((h) => [h.id, h.name]));
  const noAppsChosen = action === "winget-upgrade" && chosenApps.length === 0;

  const toggleApp = (id: string, on: boolean) =>
    setChosenApps((cur) =>
      on ? [...cur, id] : cur.filter((existing) => existing !== id)
    );

  const onSubmit = async () => {
    setIsSubmitting(true);
    try {
      const resp = await patchAPI.queue({
        action,
        host_ids: hosts.map((h) => h.id),
        ...(action === "windows-update-now" ? { reboot } : {}),
        ...(action === "winget-upgrade" ? { apps: chosenApps, force } : {}),
      });
      const queued = resp.queued?.length ?? 0;
      const skipped = resp.skipped ?? [];
      if (queued > 0) {
        notify.success(
          `${ACTION_LABELS[action]}: queued on ${queued} ${
            queued === 1 ? "host" : "hosts"
          }.`
        );
      }
      onQueued();
      if (skipped.length > 0) {
        setResult(resp);
      } else {
        onExit();
      }
    } catch (e) {
      notify.error(getErrorReason(e) || "Couldn't queue the action.", {
        response: e,
      });
    } finally {
      setIsSubmitting(false);
    }
  };

  if (result) {
    return (
      <Modal
        title="Some hosts were skipped"
        onExit={onExit}
        className={baseClass}
      >
        <>
          <p>
            Queued on {result.queued?.length ?? 0}. These hosts were skipped:
          </p>
          <ul className={`${baseClass}__hosts`}>
            {(result.skipped ?? []).map((s) => (
              <li key={s.host_id}>
                <strong>{names.get(s.host_id) ?? `Host ${s.host_id}`}</strong>:{" "}
                {s.reason}
              </li>
            ))}
          </ul>
          <ModalFooter
            primaryButtons={<Button onClick={onExit}>Done</Button>}
          />
        </>
      </Modal>
    );
  }

  return (
    <Modal
      title={ACTION_LABELS[action]}
      onExit={onExit}
      className={baseClass}
      isContentDisabled={isSubmitting}
    >
      <>
        <p>{DESCRIPTIONS[action]}</p>
        <p>
          {hosts.length === 1 ? "This host:" : `These ${hosts.length} hosts:`}
        </p>
        <ul className={`${baseClass}__hosts`}>
          {hosts.map((h) => (
            <li key={h.id}>
              {h.name}
              {h.online ? "" : " (offline: runs when it next checks in)"}
            </li>
          ))}
        </ul>

        {action === "windows-update-now" && (
          <fieldset className={`${baseClass}__options`}>
            <legend>Restart</legend>
            <Radio
              id="ledo-patch-reboot-later"
              name="ledo-patch-reboot"
              value="later"
              checked={reboot === "later"}
              onChange={() => setReboot("later")}
              label="Outside working hours"
              helpText="Windows restarts outside active hours, or at the ring's deadline."
            />
            <Radio
              id="ledo-patch-reboot-now"
              name="ledo-patch-reboot"
              value="now"
              checked={reboot === "now"}
              onChange={() => setReboot("now")}
              label="Five minutes after installing"
              helpText="Only if an update needs it. Whoever is signed in gets a five-minute warning."
            />
          </fieldset>
        )}

        {action === "winget-upgrade" && (
          <fieldset className={`${baseClass}__options`}>
            <legend>Apps</legend>
            {apps.map((a) => (
              <Checkbox
                key={a.id}
                name={`ledo-patch-app-${a.id}`}
                ariaLabel={a.name || a.id}
                value={chosenApps.includes(a.id)}
                onChange={(on: boolean) => toggleApp(a.id, on)}
              >
                {a.name || a.id}
              </Checkbox>
            ))}
            <Checkbox
              name="ledo-patch-force"
              ariaLabel="Upgrade even if the app is open"
              value={force}
              onChange={(on: boolean) => setForce(on)}
              helpText="Otherwise an app that is open is skipped, so nobody loses work."
            >
              Upgrade even if the app is open
            </Checkbox>
          </fieldset>
        )}

        <ModalFooter
          primaryButtons={
            <>
              <Button variant="secondary" onClick={onExit}>
                Cancel
              </Button>
              <Button
                variant={action === "remove-policy" ? "alert" : "default"}
                onClick={onSubmit}
                isLoading={isSubmitting}
                disabled={noAppsChosen || hosts.length === 0}
              >
                {`Queue on ${hosts.length} ${
                  hosts.length === 1 ? "host" : "hosts"
                }`}
              </Button>
            </>
          }
        />
      </>
    </Modal>
  );
};

export default ActionModal;
