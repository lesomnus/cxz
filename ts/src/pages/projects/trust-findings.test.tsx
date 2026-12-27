import { afterEach, describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { findingClasses } from "./config-trust";
import { TrustFindings } from "./trust-findings";
import { localeStore } from "#src/shared/i18n/i18n.ts";

const text = (html: string) => html.replace(/<[^>]*>/g, "|");

describe("trust findings", () => {
  afterEach(() => localeStore.activate("en"));

  it("marks each finding with its kind, in the person's language", async () => {
    const groups = [
      {
        id: "a",
        findings: findingClasses.map((kind) => ({ text: `at ${kind}`, kind })),
      },
    ];
    const english = renderToStaticMarkup(<TrustFindings groups={groups} />);
    expect(text(english)).toContain("Host path");
    expect(english.match(/data-class="unknown"/g)).toHaveLength(1);
    await localeStore.activate("ko");
    const korean = text(
      renderToStaticMarkup(<TrustFindings groups={groups} />),
    );
    for (const label of ["호스트 경로", "호스트에서 실행", "판단할 수 없음"])
      expect(korean).toContain(label);
    // The finding itself is the manager's sentence.
    expect(korean).toContain("at path");
  });

  it("marks unclassified findings as unknown", () => {
    const html = renderToStaticMarkup(
      <TrustFindings
        groups={[
          {
            id: "a",
            label: "One",
            findings: [
              { text: "x", kind: "unknown" },
              { text: "x", kind: "unknown" },
            ],
          },
        ]}
      />,
    );
    expect(html.match(/data-class="unknown"/g)).toHaveLength(2);
    expect(text(html).match(/One/g)).toHaveLength(2);
  });
});
