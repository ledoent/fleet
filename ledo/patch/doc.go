// Package patch is the Ledo fork's Windows update module for Fleet.
//
// It replaces free-form scripting with a small set of fixed, typed actions:
//
//   - apply-policy: Windows Update for Business deadlines, active hours and
//     deferral, plus Chrome/Edge relaunch policy, written as registry policy.
//   - remove-policy: removes exactly what apply-policy wrote.
//   - windows-update-now: searches, downloads and installs updates through
//     the Windows Update Agent API.
//   - winget-upgrade: upgrades allowlisted apps with winget, after checking
//     the installer's Authenticode signer.
//
// Actions are rendered server-side from the PowerShell templates in scripts/,
// with every parameter validated, and queued through Fleet's own (MIT) host
// script queue. orbit runs them as SYSTEM and posts the output back; the
// module parses the final "LEDOPATCH:{json}" line.
//
// The module also wraps fleet.Service so that the stock free-form script and
// software install entry points are refused (lockdown.go). Turning scripts on
// in the agent is only safe with that wrapper in place.
//
// Rules for this directory (enforced by ledo/ci/footprint.sh):
//   - clean-room: nothing here imports or copies anything under ee/;
//   - upstream tables are written only through fleet.Datastore methods, and
//     read with plain SQL that the integration tests exercise;
//   - our own tables are prefixed ledo_patch_ and have their own goose
//     status table, so the stock image runs unchanged against the same DB.
package patch
