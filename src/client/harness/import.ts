// Settings › Plugins › Import: read the office machine's own Claude Code, Codex, Cursor and Gemini
// CLI setup, show everything it found, and write it as a plugin only when an admin confirms.

import type { Net } from "../net";
import type {
  CustomImportPreview,
  CustomImportSource,
  ServerMsg,
} from "../../shared/protocol";
import { h } from "../ui/dom";

let shown: { scope: "machine" | "floor"; preview: CustomImportPreview } | null =
  null;
let asked: "machine" | "floor" | null = null;
let repaint: (() => void) | null = null;
let pending = "";

/** Takes the preview the office sends back, and drops it once the plugin is written. */
export function routeImportMessage(msg: ServerMsg) {
  if (msg.t === "custom.import.preview" && asked) {
    shown = { scope: asked, preview: msg.preview };
    asked = null;
    repaint?.();
  } else if (msg.t === "custom" && shown && !asked) {
    const written = [msg.state.machine, msg.state.floor].some((s) =>
      s?.plugins.some((p) => p.name === pending),
    );
    if (written) ((shown = null), (pending = ""), repaint?.());
  }
}
/** Forget the preview, as Settings closes. */
export function closeImport() {
  shown = null;
  asked = null;
  repaint = null;
}

const list = (title: string, items: (string | HTMLElement)[]) =>
  items.length
    ? h(
        "div.hx-import-part",
        {},
        h("b", {}, title),
        h("ul", {}, ...items.map((i) => h("li", {}, i))),
      )
    : null;

function source(s: CustomImportSource): HTMLElement {
  return h(
    "li.hx-import-source",
    {},
    h("h4", {}, s.cli, h("small", {}, ` ${s.files.join(", ")}`)),
    list("Skills", s.skills),
    list(
      "MCP servers",
      s.mcp.map((m) =>
        h(
          "span",
          {},
          h("code", {}, m.name),
          ` runs ${m.run}`,
          m.env.length
            ? h(
                "small",
                {},
                ` (env ${m.env.join(", ")}, values copied, not shown)`,
              )
            : null,
        ),
      ),
    ),
    list(
      "Hooks",
      s.hooks.map((k) =>
        h("span", {}, h("code", {}, k.event), ` ${k.command}`),
      ),
    ),
  );
}

/** The Import section of the Plugins pane, for admins. */
export function importSection(
  net: Net,
  scope: "machine" | "floor",
): HTMLElement {
  const box = h("section.hx-import");
  const paint = () => {
    if (!shown || shown.scope !== scope) {
      box.replaceChildren(
        h("h3", {}, "Import my agent setup"),
        h(
          "p.hx-set-note",
          {},
          "Read the rules, skills, MCP servers and hooks that Claude Code, Codex, Cursor and Gemini CLI already have on the office’s computer, and see them before anything is written.",
        ),
        h(
          "button.btn",
          {
            type: "button",
            disabled: asked !== null,
            onclick: () => (
              (asked = scope),
              net.send({ t: "custom.import.preview", scope }),
              paint()
            ),
          },
          asked ? "Reading…" : "Look for a setup to import",
        ),
      );
      return;
    }
    const p = shown.preview;
    const found = p.sources.length > 0;
    const name = h("input.hx-import-name", {
      type: "text",
      value: p.name,
      "aria-label": "Plugin name",
      spellcheck: "false",
    }) as HTMLInputElement;
    const parts: (HTMLElement | null)[] = [
      h("h3", {}, "Import my agent setup"),
      found
        ? h("ul.hx-import-sources", {}, ...p.sources.map(source))
        : h("p.hx-set-note", {}, "Nothing was found to import."),
      p.rules
        ? h(
            "div.hx-import-part",
            {},
            h("b", {}, "Rules"),
            h("pre.hx-import-rules", {}, p.rules),
          )
        : null,
      p.skipped.length ? list("Left out", p.skipped) : null,
      h(
        "div.hx-set-actions",
        {},
        found ? h("label", {}, "Plugin name ", name) : null,
        h(
          "button.btn",
          { type: "button", onclick: () => ((shown = null), paint()) },
          found ? "Cancel" : "Close",
        ),
        found
          ? h(
              "button.btn.primary",
              {
                type: "button",
                onclick: () => (
                  (pending = name.value.trim()),
                  net.send({ t: "custom.import", scope, name: pending })
                ),
              },
              "Create the plugin",
            )
          : null,
      ),
    ];
    box.replaceChildren(...parts.filter((e): e is HTMLElement => !!e));
  };
  repaint = paint;
  paint();
  return box;
}
