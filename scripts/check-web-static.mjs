#!/usr/bin/env node
// Static AntD-only constraints for SubFusion's production web sources.
//
// Enforces docs/architecture/web-ui.md on the files shipped by `vite build`
// under web/src:
//   - no project stylesheets; the only allowed stylesheet import is the official
//     `antd/dist/reset.css` from the entry module;
//   - no inline `style` attributes in JSX;
//   - no ProComponents, Tailwind, drag-and-drop or CSS-in-JS imports.
//
// Test sources are excluded: they assert on these patterns and are not shipped.
// Comment and string contents are removed before the style-attribute scan, so a
// `style` variable or a string that merely contains `style={` is not reported.
// The check uses only the Node.js standard library and never imports the web
// project's dependencies; Node is a build-time tool here, exactly like the
// `web/` build itself.
//
// Usage: node scripts/check-web-static.mjs <web/src>
// Exit codes: 0 clean, 1 violations, 2 usage error.

import { readdirSync, readFileSync } from "node:fs";
import { join, relative, sep } from "node:path";

const root = process.argv[2];
if (!root) {
  console.error("usage: node scripts/check-web-static.mjs <web/src>");
  process.exit(2);
}

const STYLESHEET_FILE = /\.(?:css|scss|less|sass)$/;
const STYLESHEET_IMPORT = /\.(?:css|scss|less|sass)$/;
const ALLOWED_STYLE_IMPORT_FILE = "main.tsx";
const ALLOWED_STYLE_IMPORT_SPECIFIER = "antd/dist/reset.css";
// ProComponents, Tailwind, drag-and-drop libraries and CSS-in-JS libraries are
// forbidden by the UI contract; Ant Design and its official icons are the only
// component sources.
const FORBIDDEN_IMPORTS = [
  /^@ant-design\/pro-/,
  /^@dnd-kit\//,
  /^@emotion\//,
  /^styled-components$/,
  /^react-dnd/,
  /^react-beautiful-dnd$/,
  /^@hello-pangea\/dnd$/,
  /^sortablejs$/,
  /tailwind/,
];

function walk(dir) {
  const files = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const absolute = join(dir, entry.name);
    if (entry.isDirectory()) {
      files.push(...walk(absolute));
    } else {
      files.push(absolute);
    }
  }
  return files;
}

function relativePath(absolute) {
  return relative(root, absolute).split(sep).join("/");
}

function isProductionSource(absolute) {
  if (!/\.(?:ts|tsx)$/.test(absolute)) {
    return false;
  }
  if (/\.test\.(?:ts|tsx)$/.test(absolute)) {
    return false;
  }
  return !relativePath(absolute).split("/").includes("test");
}

// scan returns two views of one source file:
//   withStrings: comments removed, string contents kept (for import specifiers);
//   stripped:    comments removed and string contents blanked, quotes kept (for
//                attribute checks, so string text cannot produce false positives).
function scan(source) {
  let withStrings = "";
  let stripped = "";
  let i = 0;
  while (i < source.length) {
    const ch = source[i];
    const next = i + 1 < source.length ? source[i + 1] : "";
    if (ch === "/" && next === "/") {
      const end = source.indexOf("\n", i);
      const stop = end === -1 ? source.length : end;
      const blank = " ".repeat(stop - i);
      withStrings += blank;
      stripped += blank;
      i = stop;
      continue;
    }
    if (ch === "/" && next === "*") {
      const end = source.indexOf("*/", i + 2);
      const stop = end === -1 ? source.length : end + 2;
      const blank = " ".repeat(stop - i);
      withStrings += blank;
      stripped += blank;
      i = stop;
      continue;
    }
    if (ch === "'" || ch === '"' || ch === "`") {
      let end = i + 1;
      while (end < source.length) {
        if (source[end] === "\\") {
          end += 2;
          continue;
        }
        if (source[end] === ch) {
          end += 1;
          break;
        }
        end += 1;
      }
      const literal = source.slice(i, end);
      withStrings += literal;
      stripped +=
        literal[0] +
        " ".repeat(Math.max(0, literal.length - 2)) +
        (literal.length > 1 ? literal[literal.length - 1] : "");
      i = end;
      continue;
    }
    withStrings += ch;
    stripped += ch;
    i += 1;
  }
  return { withStrings, stripped };
}

// importSpecifiers extracts static, re-exported and dynamic import specifiers.
// Import statements are line-anchored so prose inside code strings is not
// mistaken for an import.
function importSpecifiers(withStrings) {
  const specifiers = [];
  const patterns = [
    /(?:^|[\n;])\s*import\s+['"]([^'"]+)['"]/g,
    /(?:^|[\n;])\s*(?:import|export)\s+[^;\n]*?\bfrom\s+['"]([^'"]+)['"]/g,
    /\bimport\s*\(\s*['"]([^'"]+)['"]\s*\)/g,
  ];
  for (const pattern of patterns) {
    for (const match of withStrings.matchAll(pattern)) {
      specifiers.push(match[1]);
    }
  }
  return specifiers;
}

function lineNumber(text, index) {
  let line = 1;
  for (let i = 0; i < index; i += 1) {
    if (text[i] === "\n") {
      line += 1;
    }
  }
  return line;
}

let files;
try {
  files = walk(root);
} catch (error) {
  console.error(`web-static: cannot read ${root}: ${error.message}`);
  process.exit(2);
}

const problems = [];
const stylesheets = files.filter((file) => STYLESHEET_FILE.test(file));
for (const file of stylesheets) {
  problems.push(`${relativePath(file)}: project stylesheet files are not allowed`);
}

const productionSources = files.filter(isProductionSource);
if (productionSources.length === 0) {
  console.error(`web-static: no production sources found under ${root}`);
  process.exit(1);
}

let styleImportFound = false;
for (const file of productionSources) {
  const rel = relativePath(file);
  const source = readFileSync(file, "utf8");
  const { withStrings, stripped } = scan(source);

  for (const specifier of importSpecifiers(withStrings)) {
    if (STYLESHEET_IMPORT.test(specifier)) {
      if (rel === ALLOWED_STYLE_IMPORT_FILE && specifier === ALLOWED_STYLE_IMPORT_SPECIFIER) {
        styleImportFound = true;
        continue;
      }
      problems.push(`${rel}: unexpected stylesheet import "${specifier}"`);
    }
    if (FORBIDDEN_IMPORTS.some((pattern) => pattern.test(specifier))) {
      problems.push(`${rel}: forbidden UI/styling dependency "${specifier}"`);
    }
  }

  const styleAttribute = /\bstyle=\{|\bstyle="/g;
  for (const match of stripped.matchAll(styleAttribute)) {
    problems.push(
      `${rel}:${lineNumber(stripped, match.index)}: inline style attributes are not allowed`,
    );
  }
}

if (!styleImportFound) {
  problems.push(`${ALLOWED_STYLE_IMPORT_FILE}: missing "import 'antd/dist/reset.css'" entry stylesheet import`);
}

if (problems.length > 0) {
  for (const problem of problems) {
    console.error(problem);
  }
  console.error(`web-static: ${problems.length} violation(s)`);
  process.exit(1);
}

console.log(
  `web-static: OK (${productionSources.length} production source file(s), no project stylesheets, no inline styles, no forbidden imports)`,
);
