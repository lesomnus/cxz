import { t } from "#src/shared/i18n/i18n.ts";
import type { FindingClass, TrustFinding } from "./config-trust";
import styles from "./project-actions.module.css";

const labels = {
  path: "Host path",
  command: "Runs on the host",
  engine: "Host's Docker",
  privilege: "Privileges",
  namespace: "Host namespace",
  data: "Other data",
  unknown: "Cannot be judged",
} as const satisfies Record<FindingClass, string>;

type Groups = { id: string; label?: string; findings: TrustFinding[] }[];

/** The question a start stops at, wherever a person started it from. */
export function TrustQuestion({ groups }: { groups: Groups }) {
  return (
    <>
      <p>
        {t(
          "This project's devcontainer configuration asks for access beyond its container. Start it only if you trust this configuration.",
        )}
      </p>
      <TrustFindings groups={groups} />
      <p className="muted">
        {t("You will be asked again if the configuration changes.")}
      </p>
    </>
  );
}

// What a person says yes to, in the manager's words, which are English in every
// language, each marked with the kind of access it is.
export function TrustFindings({ groups }: { groups: Groups }) {
  return (
    <ul className={styles.findings}>
      {groups.flatMap((group) =>
        group.findings.map((finding, i) => (
          <li key={`${group.id}/${i}`} data-class={finding.kind}>
            {finding.kind && (
              <span className={styles.findingKind}>
                {t(labels[finding.kind])}
              </span>
            )}
            {group.label && <strong>{group.label}: </strong>}
            <code>{finding.text}</code>
          </li>
        )),
      )}
    </ul>
  );
}
