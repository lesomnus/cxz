import { Icon } from "#src/shared/icons/icon.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { useTheme } from "#src/shared/theme/theme.tsx";
import { t, translateKnown, currentLocale } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import {
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type Ref,
} from "react";
import { flushSync } from "react-dom";
import { Button, CardActions, ConfirmButton } from "@lesomnus/nox";
import previewStyles from "./paste-preview.module.css";
import { useFloatingCard } from "#src/features/session/cards/floating-card.tsx";
import { indentEdit } from "./composer-indent";
import { useCommandSuggestions } from "./command-suggestions";
import {
  useMentionSuggestions,
  type MentionContext,
} from "./mention-suggestions";
import type { ComposerCommand } from "./composer-commands";
import { usePathSuggestions } from "./path-suggestions";
import type { LookupPaths } from "./composer-paths";
import {
  backtickSelectionEdit,
  inlineBacktickEdit,
  inlineCodeRanges,
  listNewlineEdit,
} from "./composer-markdown";
import {
  ControlCharacter,
  controlCharacters,
} from "#src/shared/content/control-characters.tsx";
import {
  useSettings,
  useEditorSettings,
} from "#src/shared/settings/settings.ts";
import { paletteVariables } from "#src/shared/settings/editor-settings.ts";
import {
  codeBlocks,
  codeSyntax,
  codeSyntaxes,
  highlightCodeLines,
  resolvedCodeSyntax,
  moveCodeSyntaxChoices,
  type CodeBlock,
  type CodeToken,
} from "./composer-code";
import {
  createPaste,
  createFileChip,
  MAX_PASTE_BYTES,
  MAX_PASTE_CACHE_BYTES,
  needsPasteChip,
  defaultPasteSendMode,
  wholePasteSelection,
  expandPastes,
  isTextPaste,
  isImagePaste,
  type ComposerPaste,
} from "./composer-pastes";
import {
  PasteEditHistory,
  PasteProjection,
  type PasteEditSelections,
  type ProjectedPasteRange,
} from "./paste-projection";
import type { PastePresentation } from "./paste-presentation";
import { droppedFiles, pickedFiles, type PickedFile } from "./composer-files";
import { MAX_UPLOAD_BYTES, type UploadFile } from "./composer-upload";
import { useFileDrag } from "./use-file-drag";
import { detectSecretPaste } from "#src/shared/content/secret-paste.ts";
import { prepareSecretPaste, type SecretFiles } from "./secret-paste";
import { SecretPreview } from "./secret-preview";
import { SecretPreviewBody } from "./secret-preview-body";
import { PasteChip } from "./paste-chip";
import { ImagePastePreview } from "./image-paste-preview";
import {
  ImagePreviewBody,
  ImagePreviewActions,
} from "#src/shared/components/image-preview.tsx";
import type { DownloadAttachment } from "./composer-download";
import { reserveChip } from "./chip-reservation";
import {
  restoreEditorSelection,
  type EditorSelection,
} from "./editor-selection";

export type ComposerEditorHandle = {
  insertFiles: (files: readonly File[]) => void;
  insertText: (text: string) => void;
};

export function ComposerEditor({
  value: source,
  pastes,
  onChange: onSourceChange,
  readOnly = false,
  canSend,
  onSubmitShortcut,
  commands,
  lookupPaths,
  workspace,
  ariaLabel = t("Message"),
  placeholder = t("Continue the conversation…"),
  editorRef,
  upload,
  secretFiles,
  downloadAttachment,
  detectSecrets = false,
  onUploadChange,
  mentions,
  autoFocus = false,
  initialSelection,
  onSelectionChange,
}: {
  value: string;
  pastes: Map<string, ComposerPaste>;
  onChange: (value: string) => void;
  readOnly?: boolean;
  canSend?: boolean;
  onSubmitShortcut?: () => void;
  commands?: readonly ComposerCommand[];
  lookupPaths?: LookupPaths;
  workspace?: string;
  ariaLabel?: string;
  placeholder?: string;
  editorRef?: Ref<ComposerEditorHandle>;
  upload?: UploadFile;
  secretFiles?: SecretFiles;
  downloadAttachment?: DownloadAttachment;
  detectSecrets?: boolean;
  onUploadChange?: () => void;
  mentions?: MentionContext;
  autoFocus?: boolean;
  initialSelection?: EditorSelection;
  onSelectionChange?: (selection: EditorSelection) => void;
}) {
  useLocale();
  const input = useRef<HTMLTextAreaElement>(null);
  const theme = useTheme();
  const editorSettings = useEditorSettings("session");
  const { store: settings, snapshot: preferences } = useSettings();
  const wordWrap = preferences.document["composer.wordWrap"] !== false;
  const showControls =
    preferences.document["composer.showControlCharacters"] === true;
  const controlMirror = useRef<HTMLDivElement>(null);
  const mirror = useRef<HTMLDivElement>(null);
  const gutter = useRef<HTMLDivElement>(null);
  const openCard = useFloatingCard();
  const composing = useRef(false);
  // ClipboardEvent has no modifiers. Consume this keyboard intent when the
  // browser delivers paste, including when clipboard access is asynchronous.
  const expandedPaste = useRef(false);
  const [composition, setComposition] = useState(false);
  const frozenPresentations = useRef<
    Map<string, PastePresentation> | undefined
  >(undefined);
  const [notice, setNotice] = useState("");
  const dragging = useFileDrag(!!upload && !readOnly);
  const [, refreshUploads] = useState(0);
  const jobs = useRef(new Map<string, AbortController>());
  const queue = useRef(Promise.resolve());
  const mounted = useRef(true);
  const notify = useRef(onUploadChange);
  notify.current = onUploadChange;
  const [tabMovesFocus, setTabMovesFocus] = useState(false);
  // Source offsets survive changes to a chip's measured textarea reservation.
  const cursor = useRef<
    | { start: number; end: number; direction: "forward" | "backward" | "none" }
    | undefined
  >(undefined);
  const caretMotion = useRef<"forward" | "backward" | undefined>(undefined);
  const expectedEdit = useRef<
    | { text: string; source: string; selections: PasteEditSelections }
    | undefined
  >(undefined);
  const followOnEdit = useRef(false);
  const [chipLayouts, setChipLayouts] = useState(
    new Map<string, { label: string; text: string }>(),
  );
  const projection = new PasteProjection(
    source,
    pastes,
    frozenPresentations.current,
    chipLayouts,
  );
  const value = projection.text;
  const ranges = projection.ranges;
  const previousProjection = useRef(projection);
  const presentationSelection =
    input.current &&
    previousProjection.current.source === source &&
    previousProjection.current.text !== value
      ? {
          start: previousProjection.current.toSource(
            input.current.selectionStart,
          ),
          end: previousProjection.current.toSource(input.current.selectionEnd),
          direction: input.current.selectionDirection,
        }
      : undefined;
  const history = useRef<PasteEditHistory | null>(null);
  const handledHistory = useRef<Event | undefined>(undefined);
  const logicalHistory = useRef(false);
  history.current ??= new PasteEditHistory(projection);
  history.current.observe(projection);
  const latest = useRef({ value, source, projection, replace, readOnly });
  latest.current = { value, source, projection, replace, readOnly };
  function commit(
    nextSource: string,
    text: string,
    selections?: PasteEditSelections,
  ) {
    logicalHistory.current = false;
    history.current!.record(nextSource, text, selections);
    onSourceChange(nextSource);
  }
  function changedUploads(paste: ComposerPaste, persist = true) {
    paste.attachment?.listeners?.forEach((listener) => listener());
    paste.secret?.listeners?.forEach((listener) => listener());
    if (!mounted.current) return;
    refreshUploads((v) => v + 1);
    if (persist) notify.current?.();
  }
  function startUpload(paste: ComposerPaste) {
    if (!upload || !paste.attachment?.file || jobs.current.has(paste.token))
      return;
    const attachment = paste.attachment;
    const controller = new AbortController();
    jobs.current.set(paste.token, controller);
    attachment.state = "uploading";
    attachment.progress = 0;
    attachment.error = undefined;
    changedUploads(paste);
    const uploader = upload;
    queue.current = queue.current.then(async () => {
      try {
        controller.signal.throwIfAborted();
        const path = await uploader(
          attachment.file!,
          AbortSignal.any([controller.signal, AbortSignal.timeout(600_000)]),
          (loaded, total) => {
            if (controller.signal.aborted || attachment.state !== "uploading")
              return;
            const progress =
              total > 0
                ? Math.max(0, Math.min(100, Math.floor((loaded / total) * 100)))
                : 0;
            if (attachment.progress === progress) return;
            attachment.progress = progress;
            // Progress is transient: don't rewrite pasted bodies in storage.
            changedUploads(paste, false);
          },
        );
        controller.signal.throwIfAborted();
        attachment.path = path;
        attachment.state = "ready";
      } catch (error) {
        attachment.state = "error";
        attachment.error = controller.signal.aborted
          ? t("Upload cancelled.")
          : String(error instanceof Error ? error.message : error);
      } finally {
        jobs.current.delete(paste.token);
        changedUploads(paste);
      }
    });
  }
  function changePasteMode(paste: ComposerPaste, mode: "text" | "file") {
    // Lock reservation changes during preedit without dimming the chip.
    if (readOnly || composing.current || !isTextPaste(paste)) return;
    if (mode === "file" && !upload && !paste.attachment?.path) return;
    paste.sendAs = mode;
    if (mode === "file" && !paste.attachment) {
      const name = `paste-${paste.token.slice(7, 15)}.txt`;
      paste.attachment = {
        file: new File([paste.body], name, { type: "text/plain" }),
        name,
        state: "uploading",
      };
    }
    if (
      mode === "file" &&
      paste.attachment?.state !== "ready" &&
      upload &&
      paste.attachment?.file &&
      !jobs.current.has(paste.token)
    )
      startUpload(paste);
    else changedUploads(paste);
  }
  async function insertPicked(picking: Promise<PickedFile[]> | PickedFile[]) {
    try {
      const picked = await picking;
      if (!mounted.current || latest.current.readOnly || !upload) return;
      const chips = picked.map(({ file, name, directory }) => {
        if (file.size > MAX_UPLOAD_BYTES)
          throw new Error(t("Files are limited to 1 GiB."));
        return createFileChip(file, name, directory);
      });
      if (!chips.length) return;
      const el = input.current!;
      const selection = wholePasteSelection(
        latest.current.projection.ranges,
        el.selectionStart,
        el.selectionEnd,
      );
      for (const chip of chips) pastes.set(chip.token, chip);
      latest.current.replace(
        selection.start,
        selection.end,
        chips.map((chip) => chip.token).join("\n"),
      );
      setNotice("");
      for (const chip of chips) startUpload(chip);
    } catch (error) {
      if (mounted.current)
        setNotice(String(error instanceof Error ? error.message : error));
    }
  }
  useImperativeHandle(editorRef, () => ({
    insertText: (text) => {
      if (latest.current.readOnly) return;
      const selection = normalizedSelection();
      const before = value.slice(0, selection.start);
      const after = value.slice(selection.end);
      const prefix = before && !/\s$/.test(before) ? " " : "";
      const suffix = after && !/^\s/.test(after) ? " " : "";
      replace(selection.start, selection.end, prefix + text + suffix);
    },
    insertFiles: (files) => {
      try {
        void insertPicked(pickedFiles(files));
      } catch (error) {
        setNotice(String(error instanceof Error ? error.message : error));
      }
    },
  }));
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      for (const job of jobs.current.values()) job.abort();
    };
  }, []);
  useEffect(() => {
    for (const [token, controller] of jobs.current)
      if (!source.includes(token)) controller.abort();
  }, [source]);
  const lines = value.split("\n");
  const [highlight, setHighlight] = useState({
    text: value,
    choices: new Map<number, string>(),
  });
  let choices = highlight.choices;
  if (highlight.text !== value) {
    choices = moveCodeSyntaxChoices(highlight.text, value, choices);
    setHighlight({ text: value, choices });
  }
  const commandHints = useCommandSuggestions({
    value,
    commands: readOnly ? undefined : commands,
    input,
    composing: composition,
    accept: (name, end) => replace(0, end, name),
  });
  const pathHints = usePathSuggestions({
    value,
    input,
    composing: composition,
    lookup: readOnly ? undefined : lookupPaths,
    workspace,
    accept: (start, end, path) => replace(start, end, path),
  });
  const mentionHints = useMentionSuggestions({
    value,
    input,
    context: readOnly ? undefined : mentions,
    composing: composition,
    accept: replace,
  });
  const hints = pathHints.open
    ? pathHints
    : mentionHints.open
      ? mentionHints
      : commandHints;
  const updateSuggestions = () => {
    commandHints.updateSelection();
    pathHints.updateSelection();
    mentionHints.updateSelection();
  };
  const blocks = useMemo(
    () =>
      codeBlocks(value).map((block) => {
        const selected = choices.get(block.start) ?? block.syntax;
        const syntax = resolvedCodeSyntax(
          {
            ...block,
            syntax: selected,
            bodyStart: projection.toSource(block.bodyStart),
            bodyEnd: projection.toSource(block.bodyEnd),
          },
          source,
          pastes,
        );
        return {
          ...block,
          syntax: selected,
          detected: syntax,
          tokens: highlightCodeLines(
            value.slice(block.bodyStart, block.bodyEnd),
            syntax,
          ),
        };
      }),
    [value, source, pastes, choices],
  );
  // Plain drafts use native text painting. Fenced code keeps its mirror
  // visible during IME edits so syntax colors stay on the same paint layer.
  const decorated =
    hints.open ||
    blocks.length > 0 ||
    ranges.length > 0 ||
    lines.some((line) => inlineCodeRanges(line).length > 0);

  function syncScroll() {
    const el = input.current,
      mirrored = mirror.current,
      numbers = gutter.current;
    if (!el || !mirrored || !numbers) return;
    // Keep code backgrounds behind the native caret, while header controls and
    // chips can paint above the textarea without a transformed stacking context.
    mirrored.style.left = `${-el.scrollLeft}px`;
    mirrored.style.top = `${-el.scrollTop}px`;
    if (controlMirror.current) {
      controlMirror.current.style.left = `${-el.scrollLeft}px`;
      controlMirror.current.style.top = `${-el.scrollTop}px`;
    }
    numbers.style.transform = `translateY(${-el.scrollTop}px)`;
  }
  function measure() {
    const el = input.current,
      mirrored = mirror.current,
      numbered = gutter.current;
    // A delivered resize can outlive the DOM refs during navigation/sign-out.
    if (!el || !mirrored || !numbered) return;
    const style = getComputedStyle(el);
    const contentWidth =
      el.clientWidth -
      parseFloat(style.paddingLeft) -
      parseFloat(style.paddingRight);
    el.closest<HTMLElement>(".composer-editor")!.style.setProperty(
      "--editor-chip-max-width",
      // Leave a native character cell for rounding a reservation upward, so
      // the longest chip and its caret still fit on a single wrapped line.
      `max(0px, round(down, calc(${Math.floor(contentWidth - 2 * parseFloat(style.getPropertyValue("--ui-file-chip-caret-gap")))}px - 1ch), 1px))`,
    );
    const baseline = parseFloat(
      style.getPropertyValue("--composer-editor-height"),
    );
    // These sizes become CSS lengths; screen-space bounds would apply zoom twice.
    const contentHeight =
      parseFloat(getComputedStyle(mirrored).height) +
      parseFloat(style.paddingTop) +
      parseFloat(style.paddingBottom);
    const expanded = String(contentHeight > baseline + 1);
    if (el.dataset.expanded !== expanded) el.dataset.expanded = expanded;
    const numbers = numbered.children;
    Array.from(mirrored.children).forEach((line, index) => {
      (numbers[index] as HTMLElement).style.height =
        getComputedStyle(line).height;
    });
    syncScroll();
  }
  useLayoutEffect(() => {
    if (cursor.current !== undefined) {
      input.current!.setSelectionRange(
        projection.toDisplay(cursor.current.start),
        projection.toDisplay(cursor.current.end),
        cursor.current.direction,
      );
      cursor.current = undefined;
    } else if (presentationSelection && !composing.current) {
      input.current!.setSelectionRange(
        projection.toDisplay(presentationSelection.start),
        projection.toDisplay(presentationSelection.end),
        presentationSelection.direction,
      );
    }
    previousProjection.current = projection;
    // Controlled values can arrive after the native edit (for example, Storybook
    // args). Read the committed caret rather than the selection from that edit.
    updateSuggestions();
    measure();
    if (followOnEdit.current) {
      input.current!.scrollTop = input.current!.scrollHeight;
      syncScroll();
      followOnEdit.current = false;
    }
  }, [
    value,
    source,
    composition,
    editorSettings.tabSize,
    editorSettings.fontFamily,
    wordWrap,
    showControls,
  ]);
  useLayoutEffect(() => {
    const observer = new ResizeObserver(measure);
    observer.observe(input.current!);
    observer.observe(mirror.current!);
    return () => observer.disconnect();
  }, []);
  useLayoutEffect(() => {
    if (!autoFocus) return;
    const el = input.current!;
    const selection = restoreEditorSelection(initialSelection, source.length);
    el.setSelectionRange(
      projection.toDisplay(selection.start),
      projection.toDisplay(selection.end),
      selection.direction,
    );
    el.focus({ preventScroll: true });
    el.scrollTop = selection.scrollTop;
    el.scrollLeft = selection.scrollLeft;
    syncScroll();
    // Restore once at entry, rather than moving the caret on controlled edits.
  }, []);

  function rememberSelection() {
    const el = input.current;
    if (el)
      onSelectionChange?.({
        start: projection.toSource(el.selectionStart),
        end: projection.toSource(el.selectionEnd),
        direction: el.selectionDirection,
        scrollTop: el.scrollTop,
        scrollLeft: el.scrollLeft,
      });
  }

  function normalizedSelection() {
    const el = input.current!;
    const selection = wholePasteSelection(
      ranges,
      el.selectionStart,
      el.selectionEnd,
      caretMotion.current,
      el.selectionDirection,
    );
    if (
      selection.start !== el.selectionStart ||
      selection.end !== el.selectionEnd
    )
      el.setSelectionRange(
        selection.start,
        selection.end,
        el.selectionDirection,
      );
    return selection;
  }
  function replace(
    start: number,
    end: number,
    text: string,
    caret?: number,
    selectionEnd?: number,
    direction: "forward" | "backward" | "none" = "none",
  ) {
    if (readOnly) return;
    // Edit with native LF line breaks; untouched chips retain their original bytes.
    text = text.replaceAll("\r\n", "\n").replaceAll("\r", "\n");
    const nextSource = projection.splice(start, end, text);
    text = new PasteProjection(
      text,
      pastes,
      frozenPresentations.current,
      chipLayouts,
    ).text;
    caret ??= start + text.length;
    selectionEnd ??= caret;
    const el = input.current!;
    const next = value.slice(0, start) + text + value.slice(end);
    // Native input can commit React synchronously, including async file drops.
    // Stage the caret before that commit so it cannot rewind the next keystroke.
    const staged = new PasteProjection(
      nextSource,
      pastes,
      frozenPresentations.current,
      chipLayouts,
    );
    const sourceCaret = staged.toSource(caret);
    const sourceEnd = staged.toSource(selectionEnd);
    const selections = {
      before: {
        start: projection.toSource(el.selectionStart),
        end: projection.toSource(el.selectionEnd),
        direction: el.selectionDirection,
      },
      after: { start: sourceCaret, end: sourceEnd, direction },
    };
    expectedEdit.current = { text: next, source: nextSource, selections };
    cursor.current = selections.after;
    el.focus({ preventScroll: true });
    el.setSelectionRange(start, end);
    // Native insertion preserves the browser's undo stack and selection behavior.
    // setRangeText is the fallback for engines without insertText support.
    document.execCommand("insertText", false, text);
    // React can install the measured view before insertText returns.
    const accepted = latest.current.projection;
    if (
      el.value !== next &&
      !(accepted.source === nextSource && el.value === accepted.text)
    ) {
      el.setRangeText(text, start, end, "end");
      commit(nextSource, next, selections);
    }
    const committed =
      latest.current.projection.source === nextSource
        ? latest.current.projection
        : staged;
    el.setSelectionRange(
      committed.toDisplay(sourceCaret),
      committed.toDisplay(sourceEnd),
      direction,
    );
    expectedEdit.current = undefined;
  }
  function changeSyntax(block: CodeBlock, syntax: string) {
    setHighlight({
      text: value,
      choices: new Map(choices).set(block.start, syntax),
    });
    input.current?.focus({ preventScroll: true });
  }
  function closeCode(block: CodeBlock) {
    if (!block.closed) {
      const suffix =
        (value.endsWith("\n") ? "" : "\n") + block.indent + block.fence + "\n";
      replace(value.length, value.length, suffix);
    } else if (value[block.end] !== "\n") {
      replace(block.end, block.end, "\n");
    } else {
      input.current!.focus({ preventScroll: true });
      input.current!.setSelectionRange(block.end + 1, block.end + 1);
    }
  }
  function showPreview(range: ProjectedPasteRange) {
    input.current!.focus({ preventScroll: true });
    input.current!.setSelectionRange(range.start, range.end);
    if (isImagePaste(range.paste)) {
      openCard({
        kind: "image",
        title: () => t("Image preview"),
        wrap: (children) => (
          <ImagePastePreview paste={range.paste} download={downloadAttachment}>
            {children}
          </ImagePastePreview>
        ),
        content: () => <ImagePreviewBody />,
        footer: (close) => <ImagePreviewActions close={close} />,
      });
      return;
    }
    const retry = () => {
      if (!latest.current.readOnly) startUpload(range.paste);
    };
    const secretPreview = range.paste.secret
      ? new SecretPreview(range.paste, secretFiles)
      : undefined;
    openCard({
      kind: "paste",
      label: () =>
        range.paste.secret
          ? "Secret"
          : t(range.paste.body ? "Paste source" : "Attachment"),
      title: () =>
        range.paste.secret
          ? "Secret"
          : (range.paste.attachment?.name ??
            t("Paste · {lines} lines · {bytes}B", {
              lines: range.paste.lines,
              bytes: range.paste.bytes.toLocaleString(currentLocale()),
            })),
      content: () =>
        secretPreview ? (
          <SecretPreviewBody preview={secretPreview} />
        ) : (
          <PastePreview paste={range.paste} retry={retry} />
        ),
      footer: (close) => (
        <PastePreviewActions
          paste={range.paste}
          secretPreview={secretPreview}
          retry={retry}
          close={close}
          apply={(text) => {
            // Cards are non-modal: editing behind a preview must never replace a
            // different occurrence at a stale offset.
            if (latest.current.readOnly || latest.current.source !== source)
              return false;
            // Release a background Question's inert state before native editing.
            flushSync(close);
            latest.current.replace(
              latest.current.projection.toDisplay(range.sourceStart),
              latest.current.projection.toDisplay(range.sourceEnd),
              text,
            );
            return true;
          }}
        />
      ),
    });
  }
  let lineOffset = 0;
  let controlOffset = 0;
  return (
    <>
      <div
        className="composer-editor"
        data-composing={composition}
        data-decorated={decorated}
        data-fenced-code={blocks.length > 0 || undefined}
        data-word-wrap={wordWrap}
        data-command-open={hints === commandHints && commandHints.open}
        data-path-open={pathHints.open}
        data-file-drag={dragging}
        onDragOver={(event) => {
          if (!event.dataTransfer.types.includes("Files")) return;
          event.preventDefault();
          event.dataTransfer.dropEffect = upload && !readOnly ? "copy" : "none";
        }}
        onDrop={(event) => {
          if (!event.dataTransfer.types.includes("Files")) return;
          event.preventDefault();
          if (!readOnly && upload)
            void insertPicked(droppedFiles(event.dataTransfer));
        }}
        style={{
          fontFamily: editorSettings.fontFamily,
          tabSize: editorSettings.tabSize,
          ...paletteVariables(editorSettings.colorPalette, theme),
        }}
      >
        {dragging && (
          <div className="composer-file-drop-overlay" role="status">
            <Icon name="upload" width="24" height="24" aria-hidden="true" />
            <span>{t("Drop files or folders here")}</span>
          </div>
        )}
        <div
          className="editor-gutter"
          aria-hidden="true"
          style={{ width: `${String(lines.length).length + 2}ch` }}
        >
          <div ref={gutter}>
            {lines.map((_, index) => (
              <div key={index}>{index + 1}</div>
            ))}
          </div>
        </div>
        <div className="editor-body">
          <textarea
            ref={input}
            aria-label={ariaLabel}
            {...hints.inputProps}
            aria-description={
              tabMovesFocus
                ? t("Tab: Move focus. Ctrl+M: Switch to indentation mode.")
                : t(
                    "Tab: {action}. Shift+Tab: Outdent. Ctrl+M: Toggle Tab focus traversal.",
                    {
                      action: editorSettings.insertSpaces
                        ? t("Indent {count} spaces", {
                            count: editorSettings.indentSize,
                          })
                        : t("Insert a tab character"),
                    },
                  )
            }
            placeholder={placeholder}
            value={value}
            readOnly={readOnly}
            rows={blocks.length ? Math.min(12, Math.max(5, lines.length)) : 3}
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            wrap={wordWrap ? "soft" : "off"}
            onPointerDown={() => {
              expandedPaste.current = false;
              caretMotion.current = undefined;
            }}
            onFocus={updateSuggestions}
            onBlur={() => {
              expandedPaste.current = false;
              rememberSelection();
              updateSuggestions();
            }}
            onKeyUp={() => {
              rememberSelection();
              updateSuggestions();
            }}
            onScroll={() => {
              syncScroll();
              rememberSelection();
            }}
            onCompositionStart={() => {
              frozenPresentations.current = new Map(
                ranges.map((range) => [range.paste.token, range.presentation]),
              );
              composing.current = true;
              setComposition(true);
            }}
            onCompositionEnd={() => {
              frozenPresentations.current = undefined;
              composing.current = false;
              setComposition(false);
            }}
            onSelect={() => {
              if (!composing.current) normalizedSelection();
              updateSuggestions();
              rememberSelection();
            }}
            onBeforeInput={() => {
              if (!composing.current) normalizedSelection();
            }}
            onInput={(event) => {
              if (readOnly) return;
              const native = event.nativeEvent as InputEvent;
              const direction = native.inputType;
              if (direction !== "historyUndo" && direction !== "historyRedo")
                return;
              const el = event.currentTarget;
              let restored = history.current!.restore(el.value, direction);
              if (restored === undefined && el.value === value) {
                restored = history.current!.step(direction);
                logicalHistory.current = restored !== undefined;
              }
              if (restored === undefined) return;
              // Measured chip reservations can leave the native value unchanged
              // on undo. React onChange then never fires; onInput still does.
              handledHistory.current = native;
              const next = new PasteProjection(
                restored.source,
                pastes,
                frozenPresentations.current,
                chipLayouts,
              );
              cursor.current = restored.selection ?? {
                start: next.toSource(el.selectionStart),
                end: next.toSource(el.selectionEnd),
                direction: el.selectionDirection,
              };
              onSourceChange(restored.source);
            }}
            onChange={(event) => {
              if (handledHistory.current === event.nativeEvent) return;
              if (readOnly) return;
              const next = event.target.value;
              const inputType = (event.nativeEvent as InputEvent).inputType;
              const restored =
                inputType === "historyUndo" || inputType === "historyRedo"
                  ? history.current!.restore(next, inputType)
                  : undefined;
              const prepared =
                next === expectedEdit.current?.text
                  ? expectedEdit.current
                  : undefined;
              const nextSource =
                prepared?.source ??
                restored?.source ??
                projection.edit(next, event.target.selectionEnd);
              if (nextSource === undefined) {
                event.target.value = value;
                normalizedSelection();
                return;
              }
              followOnEdit.current =
                event.target.selectionStart === event.target.selectionEnd &&
                next.indexOf("\n", event.target.selectionEnd) < 0;
              if (restored?.selection) cursor.current = restored.selection;
              commit(nextSource, next, prepared?.selections);
              updateSuggestions();
            }}
            onPaste={(event) => {
              const expanded = expandedPaste.current;
              expandedPaste.current = false;
              if (readOnly) {
                event.preventDefault();
                return;
              }
              const text = event.clipboardData.getData("text/plain");
              if (upload && event.clipboardData.files.length) {
                event.preventDefault();
                void insertPicked(
                  pickedFiles(Array.from(event.clipboardData.files)),
                );
                return;
              }
              if (!text) return;
              const selection = normalizedSelection();
              if (expanded) {
                if (new TextEncoder().encode(text).length > MAX_PASTE_BYTES) {
                  event.preventDefault();
                  setNotice("Pastes are limited to 1 MiB.");
                } else setNotice("");
                // Let native textarea insertion preserve newlines, the caret
                // and undo without creating a paste chip or uploading a file.
                return;
              }
              const secretKind = detectSecrets && detectSecretPaste(text);
              if (secretKind) {
                event.preventDefault();
                const { paste, save } = prepareSecretPaste(
                  text,
                  secretKind,
                  secretFiles,
                );
                pastes.set(paste.token, paste);
                const controller = new AbortController();
                jobs.current.set(paste.token, controller);
                replace(selection.start, selection.end, paste.token);
                setNotice("");
                void save(controller.signal, () =>
                  changedUploads(paste, false),
                ).finally(() => {
                  jobs.current.delete(paste.token);
                  changedUploads(paste);
                });
                return;
              }
              if (!needsPasteChip(text)) return;
              event.preventDefault();
              let paste = createPaste(
                text,
                crypto.randomUUID().replaceAll("-", "").slice(0, 8),
              );
              while (pastes.has(paste.token))
                paste = createPaste(
                  text,
                  crypto.randomUUID().replaceAll("-", "").slice(0, 8),
                );
              if (paste.bytes > MAX_PASTE_BYTES) {
                setNotice("Pastes are limited to 1 MiB.");
                return;
              }
              if (
                paste.bytes +
                  [...pastes.values()].reduce(
                    (sum, p) => sum + (p.body ? p.bytes : 0),
                    0,
                  ) >
                MAX_PASTE_CACHE_BYTES
              ) {
                setNotice("Paste storage has reached 32 MiB.");
                return;
              }
              paste.sendAs = upload ? defaultPasteSendMode(text) : "text";
              if (upload && paste.sendAs === "file") {
                const id = paste.token.slice(7, 15);
                const file = new File([text], `paste-${id}.txt`, {
                  type: "text/plain",
                });
                paste = {
                  ...createFileChip(file, file.name),
                  token: paste.token,
                  body: text,
                  lines: paste.lines,
                  sendAs: paste.sendAs,
                };
              }
              pastes.set(paste.token, paste);
              setNotice("");
              replace(selection.start, selection.end, paste.token);
              if (paste.attachment) startUpload(paste);
            }}
            onCopy={(event) => {
              const selection = normalizedSelection();
              if (selection.start === selection.end) return;
              event.preventDefault();
              event.clipboardData.setData(
                "text/plain",
                expandPastes(
                  source.slice(
                    projection.toSource(selection.start),
                    projection.toSource(selection.end),
                  ),
                  pastes,
                ),
              );
            }}
            onCut={(event) => {
              const selection = normalizedSelection();
              if (selection.start === selection.end) return;
              event.preventDefault();
              event.clipboardData.setData(
                "text/plain",
                expandPastes(
                  source.slice(
                    projection.toSource(selection.start),
                    projection.toSource(selection.end),
                  ),
                  pastes,
                ),
              );
              replace(selection.start, selection.end, "");
            }}
            onKeyDown={(event) => {
              expandedPaste.current =
                !event.altKey &&
                (event.ctrlKey || event.metaKey) &&
                event.shiftKey &&
                event.key.toLowerCase() === "v";
              if (readOnly) return;
              if (event.nativeEvent.isComposing || composing.current) return;
              // A presentation-only native undo needs a source-level restore.
              // Its controlled value write can clear native redo, so retain
              // that structural undo/redo chain until the next ordinary edit.
              if (
                logicalHistory.current &&
                (event.ctrlKey || event.metaKey) &&
                !event.altKey &&
                event.key.toLowerCase() === "z"
              ) {
                const restored = history.current!.step(
                  event.shiftKey ? "historyRedo" : "historyUndo",
                );
                if (restored !== undefined) {
                  event.preventDefault();
                  cursor.current = restored.selection ?? {
                    start: restored.source.length,
                    end: restored.source.length,
                    direction: "none",
                  };
                  onSourceChange(restored.source);
                  return;
                }
              }
              // Native word movement can stop inside a chip's invisible text.
              // Snap to the edge in that direction instead of undoing the move.
              caretMotion.current =
                event.key === "ArrowLeft" || event.key === "Home"
                  ? "backward"
                  : event.key === "ArrowRight" || event.key === "End"
                    ? "forward"
                    : undefined;
              if (
                event.altKey &&
                !event.ctrlKey &&
                !event.metaKey &&
                !event.shiftKey &&
                (event.code === "KeyZ" || event.key.toLowerCase() === "z")
              ) {
                event.preventDefault();
                if (event.repeat) return;
                try {
                  settings.set("composer.wordWrap", !wordWrap);
                } catch (error) {
                  setNotice(String(error));
                }
                return;
              }
              if (hints.key(event)) return;
              const el = event.currentTarget;
              if (
                event.ctrlKey &&
                !event.altKey &&
                !event.metaKey &&
                !event.shiftKey &&
                event.key.toLowerCase() === "m"
              ) {
                event.preventDefault();
                if (event.repeat) return;
                setTabMovesFocus(!tabMovesFocus);
                setNotice(
                  tabMovesFocus
                    ? t(
                        "Tab: {action} · Shift+Tab: Outdent · Ctrl+M: Focus traversal mode",
                        {
                          action: editorSettings.insertSpaces
                            ? t("Indent {count} spaces", {
                                count: editorSettings.indentSize,
                              })
                            : t("Insert a tab character"),
                        },
                      )
                    : t("Tab: Move focus · Ctrl+M: Indentation mode"),
                );
                return;
              }
              if (
                event.key === "Tab" &&
                !event.ctrlKey &&
                !event.altKey &&
                !event.metaKey &&
                !tabMovesFocus
              ) {
                event.preventDefault();
                const direction = el.selectionDirection;
                const selection = normalizedSelection();
                const edit = indentEdit(
                  source,
                  projection.toSource(selection.start),
                  projection.toSource(selection.end),
                  event.shiftKey,
                  editorSettings,
                );
                if (source.slice(edit.from, edit.to) !== edit.text) {
                  const next = new PasteProjection(
                    source.slice(0, edit.from) +
                      edit.text +
                      source.slice(edit.to),
                    pastes,
                    frozenPresentations.current,
                  );
                  replace(
                    projection.toDisplay(edit.from),
                    projection.toDisplay(edit.to),
                    edit.text,
                    next.toDisplay(edit.start),
                    next.toDisplay(edit.end),
                    direction,
                  );
                }
                return;
              }
              if (event.ctrlKey && event.key === "Enter") {
                event.preventDefault();
                event.stopPropagation();
                if (!event.repeat) {
                  if (onSubmitShortcut) onSubmitShortcut();
                  else if (canSend) el.form?.requestSubmit();
                }
                return;
              }
              const selection = normalizedSelection();
              if (
                event.ctrlKey &&
                !event.altKey &&
                !event.metaKey &&
                (event.key === "ArrowLeft" || event.key === "ArrowRight") &&
                (selection.start === selection.end || event.shiftKey)
              ) {
                const backward = event.key === "ArrowLeft";
                const active =
                  el.selectionDirection === "backward"
                    ? selection.start
                    : selection.end;
                const adjacent = ranges.find(
                  (range) => active === (backward ? range.end : range.start),
                );
                if (adjacent) {
                  event.preventDefault();
                  const target = backward ? adjacent.start : adjacent.end;
                  const anchor = event.shiftKey
                    ? el.selectionDirection === "backward"
                      ? selection.end
                      : selection.start
                    : target;
                  el.setSelectionRange(
                    Math.min(anchor, target),
                    Math.max(anchor, target),
                    target < anchor ? "backward" : "forward",
                  );
                  return;
                }
              }
              // Pair a completed opening fence and place the native cursor on
              // the empty body line between the visible Markdown delimiters.
              if (
                event.key === "`" &&
                !event.ctrlKey &&
                !event.metaKey &&
                !event.altKey
              ) {
                if (selection.start !== selection.end) {
                  const from = projection.toSource(selection.start);
                  const to = projection.toSource(selection.end);
                  const edit = backtickSelectionEdit(source, from, to);
                  if (edit) {
                    event.preventDefault();
                    const next = new PasteProjection(
                      source.slice(0, from) + edit.text + source.slice(to),
                      pastes,
                      frozenPresentations.current,
                    );
                    replace(
                      selection.start,
                      selection.end,
                      edit.text,
                      next.toDisplay(edit.caret),
                      next.toDisplay(edit.selectionEnd),
                      el.selectionDirection,
                    );
                  }
                  return;
                }
                const lineStart =
                  value.lastIndexOf("\n", selection.start - 1) + 1;
                const prefix = value.slice(lineStart, selection.start);
                const lineEnd = value.indexOf("\n", selection.start);
                if (
                  /^ {0,3}``$/.test(prefix) &&
                  selection.start === (lineEnd < 0 ? value.length : lineEnd) &&
                  !blocks.some((b) => lineStart > b.start && lineStart <= b.end)
                ) {
                  event.preventDefault();
                  const indent = prefix.slice(0, -2);
                  replace(
                    selection.start,
                    selection.end,
                    "`\n\n" + indent + "```",
                    selection.start + 2,
                  );
                  return;
                }
                const inline = inlineBacktickEdit(
                  value,
                  selection.start,
                  blocks,
                );
                if (inline) {
                  event.preventDefault();
                  if (inline.skip)
                    el.setSelectionRange(inline.caret, inline.caret);
                  else
                    replace(
                      selection.start,
                      selection.end,
                      inline.text,
                      inline.caret,
                    );
                  return;
                }
              }
              const chip = ranges.find(
                (range) =>
                  selection.start === range.start &&
                  selection.end === range.end,
              );
              if (
                (event.ctrlKey && event.key.toLowerCase() === "p") ||
                (event.key === "Enter" && chip)
              ) {
                event.preventDefault();
                const target = chip ?? ranges[0];
                if (target) {
                  showPreview(target);
                } else setNotice("There are no paste chips in this input.");
                return;
              }
              if (
                event.key === "Enter" &&
                !event.ctrlKey &&
                !event.metaKey &&
                !event.altKey &&
                !event.shiftKey
              ) {
                const edit = listNewlineEdit(
                  value,
                  selection.start,
                  selection.end,
                  blocks,
                );
                if (edit) {
                  event.preventDefault();
                  replace(edit.from, edit.to, edit.text, edit.caret);
                  return;
                }
              }
              if (
                event.ctrlKey &&
                !event.altKey &&
                !event.metaKey &&
                !event.shiftKey &&
                event.key === "Backspace"
              ) {
                const target = [...ranges]
                  .reverse()
                  .find((range) =>
                    selection.start === selection.end
                      ? range.end <= selection.start &&
                        /^[ \t]*$/.test(value.slice(range.end, selection.start))
                      : range.start < selection.end &&
                        range.end > selection.start,
                  );
                if (target) {
                  event.preventDefault();
                  replace(
                    selection.start === selection.end
                      ? target.start
                      : selection.start,
                    selection.end,
                    "",
                  );
                  return;
                }
              }
              if (
                event.altKey ||
                event.ctrlKey ||
                event.metaKey ||
                event.shiftKey ||
                selection.start !== selection.end
              )
                return;
              const left =
                event.key === "ArrowLeft" || event.key === "Backspace";
              const right =
                event.key === "ArrowRight" || event.key === "Delete";
              const adjacent = ranges.find(
                (range) =>
                  (left && selection.start === range.end) ||
                  (right && selection.start === range.start),
              );
              if (!adjacent) return;
              if (event.key === "Backspace" || event.key === "Delete") {
                event.preventDefault();
                replace(adjacent.start, adjacent.end, "");
              } else if (left || right) {
                event.preventDefault();
                const caret = left ? adjacent.start : adjacent.end;
                el.setSelectionRange(caret, caret);
              }
            }}
          />
          {hints.overlay}
          <div className="editor-surface">
            <div className="editor-mirror" ref={mirror}>
              {lines.map((line, index) => {
                const start = lineOffset;
                lineOffset += line.length + 1;
                const block = blocks.find(
                  (b) => index >= b.startLine && index <= b.endLine,
                );
                const header = block?.startLine === index;
                const footer = block?.closed && block.endLine === index;
                const tokens =
                  block && !header && !footer
                    ? block.tokens[index - block.startLine - 1]
                    : undefined;
                const inline = block ? [] : inlineCodeRanges(line);
                function text(from: number, to: number) {
                  if (tokens)
                    return tokenSpans(tokens, from - start, to - start);
                  if (!inline.length || from === to)
                    return value.slice(from, to);
                  let offset = from - start;
                  const end = to - start;
                  const parts = inline.flatMap((range) => {
                    const left = Math.max(offset, range.start);
                    const right = Math.min(end, range.end);
                    if (left >= right) return [];
                    const plain = line.slice(offset, left);
                    offset = right;
                    return [
                      plain,
                      <span className="editor-inline-code" key={left}>
                        {line.slice(left, right)}
                      </span>,
                    ];
                  });
                  return [...parts, line.slice(offset, end)];
                }
                const chips = ranges.filter(
                  (range) =>
                    range.start >= start && range.end <= start + line.length,
                );
                let offset = start;
                const parts = chips.flatMap((range) => {
                  const fragment = (
                    <span aria-hidden="true" key={`text-${range.start}`}>
                      {text(offset, range.start)}
                    </span>
                  );
                  offset = range.end;
                  return [
                    fragment,
                    <PasteChip
                      key={range.start}
                      paste={range.paste}
                      presentation={range.presentation}
                      nativeText={value.slice(range.start, range.end)}
                      fontKey={editorSettings.fontFamily}
                      onLayout={(label, width) => {
                        const text = reserveChip(mirror.current!, width);
                        setChipLayouts((previous) => {
                          const old = previous.get(range.paste.token);
                          if (old?.label === label && old.text === text)
                            return previous;
                          const next = new Map(previous);
                          next.set(range.paste.token, { label, text });
                          if (next.size > 200)
                            next.delete(next.keys().next().value!);
                          return next;
                        });
                      }}
                      onOpen={() => showPreview(range)}
                      onSendModeChange={(mode) =>
                        changePasteMode(range.paste, mode)
                      }
                      canSendFile={!!upload || !!range.paste.attachment?.path}
                      readOnly={readOnly}
                    />,
                  ];
                });
                return (
                  <div
                    className={`editor-line${block ? " editor-code-line" : ""}${header ? " editor-code-header" : ""}${footer || (block && index === block.endLine) ? " editor-code-last" : ""}`}
                    key={index}
                  >
                    {header ? (
                      <>
                        <span aria-hidden="true" className="editor-code-fence">
                          {block!.indent + block!.fence}
                          <span className="editor-code-info">
                            {line.slice(
                              block!.indent.length + block!.fence.length,
                            )}
                          </span>
                        </span>
                        <div className="editor-code-controls">
                          <select
                            disabled={readOnly}
                            aria-label={t("Code syntax {index}", {
                              index: blocks.indexOf(block!) + 1,
                            })}
                            value={codeSyntax(block!.syntax)}
                            onChange={(event) =>
                              changeSyntax(block!, event.target.value)
                            }
                          >
                            {codeSyntaxes.map((syntax) => (
                              <option key={syntax} value={syntax}>
                                {syntax === "auto"
                                  ? t("Auto · {syntax}", {
                                      syntax: block!.detected,
                                    })
                                  : syntax}
                              </option>
                            ))}
                            {!codeSyntaxes.includes(
                              codeSyntax(block!.syntax),
                            ) && (
                              <option value={codeSyntax(block!.syntax)}>
                                {block!.syntax}
                              </option>
                            )}
                          </select>
                          <Button
                            className="toolbar-button code-close"
                            disabled={readOnly}
                            type="button"
                            aria-label={t("Close code block {index}", {
                              index: blocks.indexOf(block!) + 1,
                            })}
                            title={t("Finish code block")}
                            onClick={() => closeCode(block!)}
                          >
                            ×
                          </Button>
                        </div>
                      </>
                    ) : (
                      <>
                        {parts}
                        <span aria-hidden="true">
                          {text(offset, start + line.length) ||
                            (line.length === 0 ? "\u200b" : "")}
                        </span>
                      </>
                    )}
                  </div>
                );
              })}
            </div>
          </div>
          {showControls && (
            <div className="editor-controls-surface" aria-hidden="true">
              <div className="editor-control-mirror" ref={controlMirror}>
                {lines.map((line, index) => {
                  const start = controlOffset;
                  controlOffset += line.length + 1;
                  const hidden = ranges
                    .filter(
                      (range) =>
                        range.start >= start &&
                        range.end <= start + line.length,
                    )
                    .map((range) => ({
                      start: range.start - start,
                      end: range.end - start,
                    }));
                  return (
                    <div
                      className="editor-control-line"
                      data-empty={line.length === 0 || undefined}
                      key={index}
                    >
                      {controlCharacters(line, hidden)}
                      {index < lines.length - 1 && (
                        <ControlCharacter
                          className="editor-line-end"
                          symbol="¶"
                        >
                          {"\u200b"}
                        </ControlCharacter>
                      )}
                      {!line && "\u200b"}
                    </div>
                  );
                })}
              </div>
            </div>
          )}
        </div>
      </div>
      {notice && (
        <p className="editor-notice" role="status">
          {translateKnown(notice)}
        </p>
      )}
    </>
  );
}

function tokenSpans(tokens: CodeToken[], start: number, end: number) {
  let offset = 0;
  return tokens.map((token, index) => {
    const from = Math.max(0, start - offset);
    const to = Math.min(token.text.length, end - offset);
    offset += token.text.length;
    return to > from ? (
      <span key={index} className={token.className}>
        {token.text.slice(from, to)}
      </span>
    ) : null;
  });
}

function PastePreview({
  paste,
  retry,
}: {
  paste: ComposerPaste;
  retry: () => void;
}) {
  if (!paste.secret && paste.body) return paste.body;
  return <AttachmentPreview paste={paste} retry={retry} />;
}

function usePasteAttachment(paste: ComposerPaste, enabled = true) {
  const [, refresh] = useState(0);
  const attachment = paste.secret ?? paste.attachment;
  useEffect(() => {
    if (!enabled || !attachment) return;
    const listeners = (attachment.listeners ??= new Set());
    const listener = () => refresh((v) => v + 1);
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  }, [attachment, enabled]);
}

function AttachmentPreview({
  paste,
  retry,
}: {
  paste: ComposerPaste;
  retry: () => void;
}) {
  useLocale();
  usePasteAttachment(paste);
  return (
    <>
      {paste.attachment && (
        <p className="attachment-info">
          {paste.attachment.name} ·{" "}
          {paste.bytes.toLocaleString(currentLocale())} B
          {paste.attachment.state === "uploading" && (
            <span role="status"> · {t("Uploading…")}</span>
          )}
          {paste.attachment.error && (
            <ErrorNotice as="span" error={paste.attachment.error}>
              {" "}
              · {translateKnown(paste.attachment.error)}
            </ErrorNotice>
          )}
        </p>
      )}
      {paste.attachment?.path && (
        <p className="attachment-info">
          <code>{paste.attachment.path}</code>
        </p>
      )}
      {paste.secret && (
        <p className="attachment-info">
          {paste.secret.kind && <>{paste.secret.kind} detected · </>}
          {paste.secret.state === "uploading" ? (
            <span role="status">Preparing secret file…</span>
          ) : paste.secret.error ? (
            <ErrorNotice as="span" error={paste.secret.error} />
          ) : (
            <>
              Secret file · <code>{paste.secret.path}</code>
            </>
          )}
        </p>
      )}
      {paste.attachment?.state === "error" && (
        <Button type="button" onClick={retry} disabled={!paste.attachment.file}>
          {t("Retry upload")}
        </Button>
      )}
    </>
  );
}

function PastePreviewActions({
  paste,
  secretPreview,
  retry,
  apply,
  close,
}: {
  paste: ComposerPaste;
  secretPreview?: SecretPreview;
  retry: () => void;
  apply: (text: string) => boolean;
  close: () => void;
}) {
  const [stale, setStale] = useState(false);
  usePasteAttachment(paste, !!paste.body);
  return (
    <>
      <CardActions>
        {secretPreview && (
          <SecretExpand
            preview={secretPreview}
            disabled={stale}
            apply={(value) => setStale(!apply(value))}
          />
        )}
        {paste.body && !paste.secret && (
          <Button
            className={previewStyles.expand}
            type="button"
            disabled={stale}
            onClick={() => setStale(!apply(paste.body))}
          >
            {t("Expand")}
          </Button>
        )}
        {!!paste.body && paste.attachment?.state === "error" && (
          <Button
            type="button"
            onClick={retry}
            disabled={!paste.attachment.file}
          >
            {t("Retry upload")}
          </Button>
        )}
        <Button
          type="button"
          data-preview-close
          aria-label={t("Close paste preview")}
          onClick={close}
        >
          {t("Close")}
        </Button>
      </CardActions>
      {stale && (
        <p role="status" className="muted">
          {t("The input has changed. Reopen the chip.")}
        </p>
      )}
    </>
  );
}

function SecretExpand({
  preview,
  disabled,
  apply,
}: {
  preview: SecretPreview;
  disabled: boolean;
  apply: (value: string) => void;
}) {
  const snapshot = useSyncExternalStore(preview.subscribe, preview.getSnapshot);
  return (
    <ConfirmButton
      className={previewStyles.expand}
      type="button"
      disabled={disabled || snapshot.state !== "ready"}
      confirmationLabel="Expand secret as plain text"
      onConfirm={() => apply(snapshot.value)}
    >
      {t("Expand")}
    </ConfirmButton>
  );
}
