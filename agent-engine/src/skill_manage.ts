import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import type { ToolDefinition } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";

const SKILL_SLUG_PATTERN = /^[a-z0-9][a-z0-9-]{0,63}$/;
const SKILL_FILENAME = "SKILL.md";
const HISTORY_DIRNAME = ".history";

export interface ManagedSkillSummary {
  name: string;
  description: string;
  file_path: string;
}

export interface SkillManageOptions {
  skillsDir: string;
  reload?: () => void | Promise<void>;
}

function assertSlug(rawSlug: unknown): string {
  const slug = String(rawSlug ?? "").trim();
  if (!SKILL_SLUG_PATTERN.test(slug)) {
    throw new Error(`技能名称不合法：${slug || "(空)"}，只允许小写字母、数字与连字符，长度 1-64。`);
  }
  return slug;
}

function skillDirPath(skillsDir: string, slug: string): string {
  return join(resolve(skillsDir), slug);
}

function skillFilePath(skillsDir: string, slug: string): string {
  return join(skillDirPath(skillsDir, slug), SKILL_FILENAME);
}

function historyDirPath(skillsDir: string, slug: string): string {
  return join(resolve(skillsDir), HISTORY_DIRNAME, slug);
}

function parseDescription(markdown: string): string {
  const normalized = markdown.replace(/\r\n/g, "\n");
  if (!normalized.startsWith("---\n")) {
    return "";
  }
  const endIdx = normalized.indexOf("\n---\n", 4);
  if (endIdx === -1) {
    return "";
  }
  for (const line of normalized.slice(4, endIdx).split("\n")) {
    const match = /^description:\s*(.*)$/.exec(line.trim());
    if (match) {
      return match[1].trim().replace(/^["']|["']$/g, "");
    }
  }
  return "";
}

export function listManagedSkills(skillsDir: string): ManagedSkillSummary[] {
  const absDir = resolve(skillsDir);
  if (!existsSync(absDir)) {
    return [];
  }
  const summaries: ManagedSkillSummary[] = [];
  for (const entry of readdirSync(absDir, { withFileTypes: true })) {
    if (!entry.isDirectory() || entry.name.startsWith(".")) {
      continue;
    }
    if (!SKILL_SLUG_PATTERN.test(entry.name)) {
      continue;
    }
    const filePath = join(absDir, entry.name, SKILL_FILENAME);
    if (!existsSync(filePath) || !statSync(filePath).isFile()) {
      continue;
    }
    const markdown = readFileSync(filePath, "utf-8");
    summaries.push({
      name: entry.name,
      description: parseDescription(markdown),
      file_path: filePath,
    });
  }
  return summaries.sort((a, b) => a.name.localeCompare(b.name));
}

function backupSkill(skillsDir: string, slug: string): string {
  const source = skillFilePath(skillsDir, slug);
  if (!existsSync(source)) {
    return "";
  }
  const historyDir = historyDirPath(skillsDir, slug);
  mkdirSync(historyDir, { recursive: true });
  const stamp = new Date().toISOString().replace(/[:.]/g, "-");
  const target = join(historyDir, `${stamp}.md`);
  writeFileSync(target, readFileSync(source, "utf-8"), "utf-8");
  return target;
}

function listBackups(skillsDir: string, slug: string): string[] {
  const historyDir = historyDirPath(skillsDir, slug);
  if (!existsSync(historyDir)) {
    return [];
  }
  return readdirSync(historyDir)
    .filter((name) => name.endsWith(".md"))
    .sort();
}

function renderSkillMarkdown(slug: string, description: string, content: string): string {
  const body = content.replace(/\r\n/g, "\n").trim();
  return `---\nname: ${slug}\ndescription: ${description.trim()}\n---\n\n${body}\n`;
}

export function upsertManagedSkill(
  skillsDir: string,
  slug: string,
  description: string,
  content: string,
): { filePath: string; backupPath: string } {
  const safeSlug = assertSlug(slug);
  const desc = description.trim();
  if (!desc) {
    throw new Error("description 不能为空。");
  }
  if (!content.trim()) {
    throw new Error("content 不能为空。");
  }
  const backupPath = backupSkill(skillsDir, safeSlug);
  mkdirSync(skillDirPath(skillsDir, safeSlug), { recursive: true });
  const filePath = skillFilePath(skillsDir, safeSlug);
  writeFileSync(filePath, renderSkillMarkdown(safeSlug, desc, content), "utf-8");
  return { filePath, backupPath };
}

export function deleteManagedSkill(skillsDir: string, slug: string): { backupPath: string } {
  const safeSlug = assertSlug(slug);
  const backupPath = backupSkill(skillsDir, safeSlug);
  const dirPath = skillDirPath(skillsDir, safeSlug);
  if (existsSync(dirPath)) {
    rmSync(dirPath, { recursive: true, force: true });
  }
  return { backupPath };
}

export function rollbackManagedSkill(
  skillsDir: string,
  slug: string,
  stamp?: string,
): { filePath: string; restoredFrom: string } {
  const safeSlug = assertSlug(slug);
  const backups = listBackups(skillsDir, safeSlug);
  if (backups.length === 0) {
    throw new Error(`技能 ${safeSlug} 没有可回滚的历史版本。`);
  }
  const requested = (stamp ?? "").trim();
  const restoredFrom = requested ? backups.find((name) => name === `${requested}.md` || name === requested) : backups[backups.length - 1];
  if (!restoredFrom) {
    throw new Error(`技能 ${safeSlug} 不存在时间戳为 ${requested} 的历史版本。`);
  }
  mkdirSync(skillDirPath(skillsDir, safeSlug), { recursive: true });
  const filePath = skillFilePath(skillsDir, safeSlug);
  writeFileSync(filePath, readFileSync(join(historyDirPath(skillsDir, safeSlug), restoredFrom), "utf-8"), "utf-8");
  return { filePath, restoredFrom };
}

export function createSkillManageTool(options: SkillManageOptions): ToolDefinition {
  return {
    name: "skill_manage",
    label: "管理技能（自扩展）",
    description:
      "查看、读取、写入、删除或回滚当前 Agent 的专属技能（SKILL.md）。写入与删除会自动备份旧版本到 .history 并即时热加载，供后续轮次生效。",
    promptSnippet:
      "Manage the agent's own skills: list, read, upsert, delete, rollback. Upsert/delete auto-backup to .history and hot reload.",
    parameters: Type.Object({
      action: Type.Union(
        [
          Type.Literal("list"),
          Type.Literal("read"),
          Type.Literal("upsert"),
          Type.Literal("delete"),
          Type.Literal("rollback"),
        ],
        { description: "操作类型。" },
      ),
      slug: Type.Optional(Type.String({ description: "技能名称（小写字母、数字与连字符，例如 intel-triage）。" })),
      description: Type.Optional(Type.String({ description: "技能一句话说明（upsert 时必填）。" })),
      content: Type.Optional(Type.String({ description: "技能正文 Markdown（upsert 时必填，不含 frontmatter）。" })),
      timestamp: Type.Optional(Type.String({ description: "回滚目标历史版本时间戳，留空则回滚到最近一次备份。" })),
    }),
    execute: async (_toolCallId, params) => {
      const args = (params ?? {}) as Record<string, unknown>;
      const action = String(args.action ?? "").trim();
      try {
        if (action === "list") {
          const skills = listManagedSkills(options.skillsDir);
          const text =
            skills.length === 0
              ? `技能目录 ${resolve(options.skillsDir)} 下暂无技能。`
              : skills.map((item) => `- ${item.name}: ${item.description || "(无说明)"} → ${item.file_path}`).join("\n");
          return { content: [{ type: "text", text }], details: { ok: true, skills } };
        }
        if (action === "read") {
          const slug = assertSlug(args.slug);
          const filePath = skillFilePath(options.skillsDir, slug);
          if (!existsSync(filePath)) {
            throw new Error(`技能 ${slug} 不存在。`);
          }
          return {
            content: [{ type: "text", text: readFileSync(filePath, "utf-8") }],
            details: { ok: true, skill: slug, file_path: filePath },
          };
        }
        if (action === "upsert") {
          const slug = assertSlug(args.slug);
          const result = upsertManagedSkill(
            options.skillsDir,
            slug,
            String(args.description ?? ""),
            String(args.content ?? ""),
          );
          await options.reload?.();
          return {
            content: [
              {
                type: "text",
                text: `已写入技能 ${slug} → ${result.filePath}${result.backupPath ? `（旧版本备份：${result.backupPath}）` : ""}，已在下一轮对话生效。`,
              },
            ],
            details: { ok: true, skill: slug, ...result },
          };
        }
        if (action === "delete") {
          const slug = assertSlug(args.slug);
          const result = deleteManagedSkill(options.skillsDir, slug);
          await options.reload?.();
          return {
            content: [
              {
                type: "text",
                text: `已删除技能 ${slug}${result.backupPath ? `（备份：${result.backupPath}）` : ""}。`,
              },
            ],
            details: { ok: true, skill: slug, ...result },
          };
        }
        if (action === "rollback") {
          const slug = assertSlug(args.slug);
          const result = rollbackManagedSkill(options.skillsDir, slug, args.timestamp ? String(args.timestamp) : undefined);
          await options.reload?.();
          return {
            content: [{ type: "text", text: `已回滚技能 ${slug} 到 ${result.restoredFrom}。` }],
            details: { ok: true, skill: slug, ...result },
          };
        }
        throw new Error(`不支持的 action：${action || "(空)"}，允许 list / read / upsert / delete / rollback。`);
      } catch (err) {
        const message = err instanceof Error ? err.message : String(err);
        return {
          content: [{ type: "text", text: `技能操作失败: ${message}` }],
          details: { ok: false, error: message },
          isError: true,
        };
      }
    },
  };
}
