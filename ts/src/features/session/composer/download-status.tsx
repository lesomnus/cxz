import { Button, CompactNumber, FileChip } from "@lesomnus/nox";
import { formatBytes } from "#src/features/session/model/session-storage.ts";
import surface from "#src/shared/components/resource-surface.module.css";
import { t } from "#src/shared/i18n/i18n.ts";
import styles from "./download-status.module.css";

export type RunningDownload = {
  path: string;
  received: number;
  total?: number;
};

/** A running /download, shown the way an upload's chip shows its own transfer. */
export function DownloadStatus({
  download,
  cancel,
}: {
  download?: RunningDownload;
  cancel: () => void;
}) {
  if (!download) return null;
  const { path, received, total } = download;
  // As with an upload, 100% is the finished transfer and not the last byte.
  const percent = total && Math.min(99, Math.floor((received / total) * 100));
  const size = (bytes: number) => formatBytes(BigInt(bytes));
  return (
    <section
      className={`${surface.row} ${styles.download}`}
      aria-label={t("File download")}
    >
      <span>
        <FileChip loading pixelLayout title={path}>
          {path.split("/").at(-1) || path}
          {percent !== undefined && (
            <span className={styles.percent}>
              {" · "}
              <CompactNumber value={percent} mode="integer" digits={3} muted />%
            </span>
          )}
        </FileChip>
      </span>
      <span className={`${surface.status} ${styles.size}`}>
        {total === undefined
          ? received
            ? size(received)
            : t("Preparing…")
          : `${size(received)} / ${size(total)}`}
      </span>
      <Button type="button" onClick={cancel}>
        {t("Cancel download")}
      </Button>
    </section>
  );
}
