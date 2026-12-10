import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { basename, extname, join, resolve } from "node:path";
import { loadSkillsFromDir, type ResourceDiagnostic, type Skill } from "@earendil-works/pi-coding-agent";

export interface DiscoveredResources {
  skills: Skill[];
  skillDirs: string[];
  extensionPaths: string[];
  diagnostics: ResourceDiagnostic[];
}

const VALID_EXTENSION_SUFFIXES = new Set([".ts", ".js", ".mts", ".mjs"]);

function stripFrontmatter(markdown: string): string {
  const normalized = markdown.replace(/\r\n/g, "\n");
  if (!normalized.startsWith("---\n")) {
    return normalized.trim();
  }
  const endIdx = normalized.indexOf("\n---\n", 4);
  if (endIdx === -1) {
    return normalized.trim();
  }
  return normalized.slice(endIdx + 5).trim();
}

export function discoverExtensionEntries(dir: string): string[] {
  const absDir = resolve(dir);
  if (!existsSync(absDir)) {
    return [];
  }
  const entries = readdirSync(absDir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name));
  const resolved: string[] = [];

  for (const entry of entries) {
    if (entry.name.startsWith(".") || entry.name === "node_modules") {
      continue;
    }
    const fullPath = join(absDir, entry.name);
    if (entry.isFile()) {
      const ext = extname(entry.name).toLowerCase();
      if (
        VALID_EXTENSION_SUFFIXES.has(ext) &&
        !entry.name.endsWith(".test.ts") &&
        !entry.name.endsWith(".test.js") &&
        !entry.name.endsWith(".d.ts")
      ) {
        resolved.push(fullPath);
      }
      continue;
    }
    if (entry.isDirectory()) {
      const candidates = [
        join(fullPath, "index.ts"),
        join(fullPath, "index.js"),
        join(fullPath, "package.json"),
      ];
      const matched = candidates.find((candidate) => existsSync(candidate) && statSync(candidate).isFile());
      if (matched) {
        resolved.push(fullPath);
      }
    }
  }
  return resolved;
}

export function discoverAgentResources(options: {
  skillsDirs: string[];
  extensionsDirs: string[];
  extensionsEnabled?: boolean;
}): DiscoveredResources {
  const skillByName = new Map<string, Skill>();
  const skillDirs: string[] = [];
  const diagnostics: ResourceDiagnostic[] = [];

  for (const rawDir of options.skillsDirs) {
    const trimmed = rawDir.trim();
    if (!trimmed) continue;
    const absDir = resolve(trimmed);
    if (!existsSync(absDir)) continue;
    skillDirs.push(absDir);
    const loaded = loadSkillsFromDir({ dir: absDir, source: `dir:${basename(absDir)}` });
    diagnostics.push(...loaded.diagnostics);
    for (const skill of loaded.skills) {
      skillByName.set(skill.name, skill);
    }
  }

  const extensionPaths: string[] = [];
  const seenExt = new Set<string>();
  if (options.extensionsEnabled !== false) {
    for (const rawDir of options.extensionsDirs) {
      const trimmed = rawDir.trim();
      if (!trimmed) continue;
      for (const entryPath of discoverExtensionEntries(trimmed)) {
        const canonical = resolve(entryPath);
        if (!seenExt.has(canonical)) {
          seenExt.add(canonical);
          extensionPaths.push(canonical);
        }
      }
    }
  }

  return {
    skills: Array.from(skillByName.values()),
    skillDirs,
    extensionPaths,
    diagnostics,
  };
}

export function readRegisteredSkillContent(skills: readonly Skill[], requestedName: string): string {
  const name = (requestedName || "").trim();
  if (!name || name.includes("/") || name.includes("\\") || name.includes("..")) {
    throw new Error(`skill "${requestedName}" is invalid or not registered`);
  }
  const skill = skills.find((item) => item.name === name);
  if (!skill) {
    throw new Error(`skill "${name}" is not registered`);
  }
  const raw = readFileSync(skill.filePath, "utf-8");
  return stripFrontmatter(raw);
}
