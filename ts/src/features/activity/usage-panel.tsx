import { Icon } from "#src/shared/icons/icon.tsx";
import { useEffect, useState, type ReactNode } from "react";
import {
  AnimatedCompactNumber,
  Button,
  CompactNumber,
  Popover,
  Section,
} from "@lesomnus/nox";
import type {
  ConversationStatsReply,
  ConversationStatsValues,
} from "#gen/cxz/session_svc_pb";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import styles from "#src/shared/components/resource-surface.module.css";
import usageStyles from "./usage-report.module.css";
import { UsageActivity } from "./usage-activity";
import { usageDateAge, type ActivityDay } from "./usage-activity-data";

type UsageMetric = {
  label: string;
  value: number | bigint | undefined;
  description?: string;
  prefix?: string;
};
export type UsagePanelRead = {
  data?: ConversationStatsReply;
  loading: boolean;
  fromCache: boolean;
};

/** Usage as it is shown, whichever reads it came from. */
export function UsagePanel({
  title,
  stats,
  history,
  readError = "",
  weeks,
  onWeeksChange,
  refresh,
  refreshVersion = 0,
  animateActivity = false,
  className,
  children,
}: {
  title: string;
  /** The recent period, and its days. */
  stats: UsagePanelRead;
  /** The days of the calendar. */
  history: UsagePanelRead;
  readError?: string;
  weeks?: number;
  onWeeksChange: (weeks: number) => void;
  /** Shows a refresh button. */
  refresh?: () => void | Promise<void>;
  refreshVersion?: number;
  animateActivity?: boolean;
  className?: string;
  /** What to know before reading the numbers. */
  children?: ReactNode;
}) {
  const { locale } = useLocale();
  const [selected, setSelected] = useState<ActivityDay>();
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 60000);
    return () => clearInterval(timer);
  }, []);
  useEffect(() => setNow(Date.now()), [refreshVersion]);
  const today = new Date(now).toISOString().slice(0, 10);
  const date = selected?.date ?? today;
  const age = usageDateAge(date, now, locale);
  const selectedMs = Date.parse(`${date}T00:00:00Z`);
  const historyContainsDate =
    history.data &&
    selectedMs >= Number(history.data.fromMs) &&
    selectedMs < Number(history.data.toMs);
  const selectedValues = historyContainsDate
    ? history.data?.days.find((day) => day.date === date)?.values
    : (stats.data?.days.find((day) => day.date === date)?.values ??
      selected?.values);
  return (
    <Section
      className={`${usageStyles.report} ${className ?? ""}`}
      aria-label={title}
    >
      <div className={`${styles.row} ${usageStyles.header}`}>
        <strong>{title}</strong>
        {readError && (
          <Popover content={readError}>
            <span
              role="alert"
              aria-label={readError}
              className={usageStyles.error}
            >
              !
            </span>
          </Popover>
        )}
        {refresh && (
          <Button
            className={usageStyles.refresh}
            aria-label={t("Refresh")}
            minLoadingDuration={500}
            loading={stats.loading || history.loading}
            onClick={() => {
              setNow(Date.now());
              return refresh();
            }}
          >
            <Icon name="refresh" width="16" height="16" aria-hidden="true" />
          </Button>
        )}
      </div>
      {children}
      <section aria-label={t("Recent 30 days")} className={usageStyles.period}>
        <strong className={usageStyles.periodTitle}>
          {t("Recent 30 days")}
        </strong>
        <UsageMetrics
          values={stats.data?.total}
          unavailable={!stats.data?.total}
          animate={!stats.fromCache}
        />
      </section>
      <section
        aria-label={t("Daily statistics")}
        className={usageStyles.period}
      >
        <div className={usageStyles.dayHeader}>
          <strong className={usageStyles.periodTitle}>{date}</strong>
          <span className={usageStyles.date}>
            <time dateTime={date} aria-label={age.label}>
              {age.parts.map((part, index) =>
                part.type === "integer" ? (
                  <CompactNumber
                    key={index}
                    value={age.days}
                    label={part.value}
                    mode="integer"
                    digits={3}
                  />
                ) : (
                  part.value
                ),
              )}
            </time>
            {" · UTC"}
          </span>
        </div>
        <UsageMetrics
          values={selectedValues}
          unavailable={!historyContainsDate && !stats.data}
          animate={!(historyContainsDate ? history.fromCache : stats.fromCache)}
        />
      </section>
      <UsageActivity
        animate={animateActivity && !history.fromCache}
        today={today}
        stats={history.data}
        weeks={weeks ?? 1}
        toMs={stats.data?.toMs ?? BigInt(now)}
        loading={stats.loading || history.loading}
        selectedDate={date}
        onSelect={(day) => setSelected(day)}
        onWeeksChange={onWeeksChange}
      />
    </Section>
  );
}

function UsageMetrics({
  values,
  unavailable = false,
  animate = true,
}: {
  values?: ConversationStatsValues;
  unavailable?: boolean;
  animate?: boolean;
}) {
  const metrics: UsageMetric[] = [
    { label: t("Input tokens"), value: values?.inputTokens ?? 0n },
    { label: t("Output tokens"), value: values?.outputTokens ?? 0n },
    { label: t("Cache read"), value: values?.cacheReadTokens ?? 0n },
    { label: t("Cache write"), value: values?.cacheWriteTokens ?? 0n },
    { label: t("Finished turns"), value: values?.finishedTurns ?? 0n },
    {
      label: t("Token reports"),
      value: values?.tokenReportedTurns ?? 0n,
      description: t("Turns with reported token usage."),
    },
    {
      label: t("Cost reports"),
      value: values?.costReportedTurns ?? 0n,
      description: t("Turns with a reported cost."),
    },
    {
      label: t("Reported cost"),
      value: values?.costReportedTurns ? values.reportedCostUsd : undefined,
      prefix: "$",
    },
  ];
  return (
    <dl className={`${styles.metrics} ${usageStyles.metrics}`}>
      {metrics.map(({ label, value, description, prefix = "" }) => (
        <div key={label}>
          <dt>
            {description ? (
              <Popover content={description}>
                <span>{label}</span>
              </Popover>
            ) : (
              label
            )}
          </dt>
          <dd>
            {!unavailable && value === undefined ? (
              <span
                className={usageStyles.missing}
                role="img"
                aria-label={t("Not reported")}
              >
                -
              </span>
            ) : (
              <span className={usageStyles.value}>
                {prefix && !unavailable && (
                  <span className={usageStyles.prefix} aria-hidden="true">
                    {prefix}
                  </span>
                )}
                <AnimatedCompactNumber
                  value={unavailable ? NaN : Number(value)}
                  label={unavailable ? t("Unavailable") : `${prefix}${value}`}
                  muted={unavailable}
                  animate={animate}
                />
              </span>
            )}
          </dd>
        </div>
      ))}
    </dl>
  );
}
