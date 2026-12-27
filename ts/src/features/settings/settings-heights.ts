// How tall the parts of Settings were, so that one leaves room for what it is
// about to show. It is geometry of this browser, not a setting.
export const SETTINGS_HEIGHTS_KEY = "cxz.settings-heights.v1";
const most = 200;

function read(): Record<string, unknown> {
  try {
    const value = JSON.parse(localStorage.getItem(SETTINGS_HEIGHTS_KEY) ?? "");
    return value && typeof value === "object" && !Array.isArray(value)
      ? value
      : {};
  } catch {
    return {};
  }
}
// The same content is taller in a narrower column.
const keyOf = (part: string, width: number) =>
  `${part} ${Math.round(width / 50) * 50}`;

export function heightOf(part: string, width: number) {
  const value = read()[keyOf(part, width)];
  return typeof value === "number" && Number.isFinite(value) && value > 0
    ? value
    : undefined;
}

export function keepHeight(part: string, width: number, height: number) {
  const key = keyOf(part, width);
  const { [key]: last, ...others } = read();
  if (last === height || !(height > 0)) return;
  try {
    localStorage.setItem(
      SETTINGS_HEIGHTS_KEY,
      JSON.stringify(
        Object.fromEntries(
          // The latest is last, and those longest unchanged are forgotten.
          [...Object.entries(others), [key, height]].slice(-most),
        ),
      ),
    );
  } catch {
    // Without storage a part has its usual height until it is there.
  }
}
