import { readFile } from "node:fs/promises";
import { test } from "node:test";
import assert from "node:assert/strict";
import { isLocaleCode, supportedLocales } from "../data/i18n.ts";

type Messages = Record<string, unknown>;

async function loadMessages(file: string): Promise<Messages> {
  return JSON.parse(
    await readFile(new URL(`../locales/${file}`, import.meta.url), "utf8"),
  ) as Messages;
}

function flatten(value: unknown, prefix = ""): Map<string, string> {
  const entries = new Map<string, string>();
  assert.ok(value && typeof value === "object" && !Array.isArray(value));
  for (const [key, child] of Object.entries(value)) {
    const path = prefix ? `${prefix}.${key}` : key;
    if (typeof child === "string") {
      assert.ok(child.trim(), `${path} must not be empty`);
      entries.set(path, child);
    } else {
      for (const [nestedPath, text] of flatten(child, path))
        entries.set(nestedPath, text);
    }
  }
  return entries;
}

function placeholders(value: string): string[] {
  return [...value.matchAll(/\{([^{}]+)\}/g)].map((match) => match[1]!).sort();
}

test("every locale has the same non-empty keys and placeholders", async () => {
  const [reference, ...translations] = await Promise.all(
    supportedLocales.map(async (locale) => ({
      locale: locale.code,
      messages: flatten(await loadMessages(locale.file)),
    })),
  );
  assert.ok(reference);

  for (const translation of translations) {
    assert.deepEqual(
      [...translation.messages.keys()].sort(),
      [...reference.messages.keys()].sort(),
      `${translation.locale} keys must match ${reference.locale}`,
    );
    for (const [key, source] of reference.messages)
      assert.deepEqual(
        placeholders(translation.messages.get(key)!),
        placeholders(source),
        `${translation.locale}:${key} placeholders must match`,
      );
  }
});

test("locale manifest accepts only published locale codes", () => {
  assert.equal(isLocaleCode("en"), true);
  assert.equal(isLocaleCode("zh"), true);
  assert.equal(isLocaleCode("zh-CN"), false);
  assert.equal(isLocaleCode("ru"), true);
  assert.equal(isLocaleCode(null), false);
});

test("crawler files publish every localized route", async () => {
  const [robots, sitemap, manifestText] = await Promise.all([
    readFile(new URL("../public/robots.txt", import.meta.url), "utf8"),
    readFile(new URL("../public/sitemap.xml", import.meta.url), "utf8"),
    readFile(new URL("../public/site.webmanifest", import.meta.url), "utf8"),
  ]);
  assert.match(robots, /Sitemap: https:\/\/agent-notifications\.com\/sitemap\.xml/);
  for (const path of ["", ...supportedLocales.filter((locale) => locale.code !== "en").map((locale) => `${locale.code}/`)])
    assert.match(sitemap, new RegExp(`<loc>https://agent-notifications\\.com/${path}</loc>`));
  // Localized relationships are maintained in each generated HTML head, where
  // the browser discovery test verifies the full reciprocal set on every page.
  // Do not publish a second, potentially incomplete set in the sitemap.
  assert.doesNotMatch(sitemap, /\bhreflang\s*=/);
  const manifest = JSON.parse(manifestText);
  assert.equal(manifest.start_url, "/");
  assert.equal(manifest.scope, "/");
});

// Each locale must expose the common products without restoring source-only Qoder UI.
test("every locale names Cursor, Qoder and Pi and explains their common installer", async () => {
  for (const locale of supportedLocales) {
    const messages = flatten(await loadMessages(locale.file));
    assert.equal(messages.get("install.products.cursor"), "Cursor CLI", locale.code);
    assert.equal(messages.get("install.products.qoder"), "Qoder", locale.code);
    for (const product of ["Cursor CLI", "Qoder", "Pi"])
      assert.ok(messages.get("install.availability")!.includes(product), `${locale.code}:${product}`);
    assert.match(messages.get("install.cursor.scope")!, /Linux amd64/, locale.code);
    assert.ok(messages.has("install.cursor.restart"), locale.code);
    for (const product of ["Claude", "Codex CLI", "Cursor CLI", "Qoder", "OpenCode", "Gemini", "Pi"])
      assert.ok(messages.get("install.agentNotify.hint")!.includes(product), `${locale.code}:${product}`);
    for (const key of ["source", "build", "install"])
      assert.equal(messages.has(`install.qoder.${key}`), false, `${locale.code}:${key}`);
  }
});
