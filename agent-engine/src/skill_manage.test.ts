import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import {
  createSkillManageTool,
  deleteManagedSkill,
  listManagedSkills,
  rollbackManagedSkill,
  upsertManagedSkill,
} from "./skill_manage.ts";

let skillsDir = "";

beforeEach(() => {
  skillsDir = mkdtempSync(join(tmpdir(), "mf-skills-"));
});

afterEach(() => {
  rmSync(skillsDir, { recursive: true, force: true });
});

function readSkill(slug: string): string {
  return readFileSync(join(skillsDir, slug, "SKILL.md"), "utf-8");
}

describe("skill_manage", () => {
  test("upsert 写入 frontmatter 并可被 list 读取", () => {
    const result = upsertManagedSkill(skillsDir, "intel-triage", "情报分级技能", "第一步：校验时效。");
    expect(existsSync(result.filePath)).toBe(true);
    expect(result.backupPath).toBe("");
    const markdown = readSkill("intel-triage");
    expect(markdown).toContain("name: intel-triage");
    expect(markdown).toContain("description: 情报分级技能");
    expect(markdown).toContain("第一步：校验时效。");

    const listed = listManagedSkills(skillsDir);
    expect(listed.length).toBe(1);
    expect(listed[0].name).toBe("intel-triage");
    expect(listed[0].description).toBe("情报分级技能");
  });

  test("upsert 覆盖旧版本时写入 .history 备份", () => {
    upsertManagedSkill(skillsDir, "daily-digest", "旧说明", "旧正文");
    const second = upsertManagedSkill(skillsDir, "daily-digest", "新说明", "新正文");
    expect(second.backupPath).toContain(join(".history", "daily-digest"));
    expect(existsSync(second.backupPath)).toBe(true);
    expect(readSkill("daily-digest")).toContain("新正文");
  });

  test("rollback 恢复最近一次备份", () => {
    upsertManagedSkill(skillsDir, "daily-digest", "旧说明", "旧正文");
    upsertManagedSkill(skillsDir, "daily-digest", "新说明", "新正文");
    const rolled = rollbackManagedSkill(skillsDir, "daily-digest");
    expect(rolled.restoredFrom.endsWith(".md")).toBe(true);
    expect(readSkill("daily-digest")).toContain("旧正文");
  });

  test("rollback 指定不存在的时间戳时报错", () => {
    upsertManagedSkill(skillsDir, "daily-digest", "说明", "正文");
    expect(() => rollbackManagedSkill(skillsDir, "daily-digest", "1970-01-01T00-00-00-000Z")).toThrow();
  });

  test("delete 移除目录并保留备份", () => {
    upsertManagedSkill(skillsDir, "proactive-watch", "说明", "正文");
    const result = deleteManagedSkill(skillsDir, "proactive-watch");
    expect(existsSync(join(skillsDir, "proactive-watch"))).toBe(false);
    expect(existsSync(result.backupPath)).toBe(true);
    expect(listManagedSkills(skillsDir).length).toBe(0);
  });

  test("非法 slug 被拒绝，无法路径穿越", () => {
    expect(() => upsertManagedSkill(skillsDir, "../escape", "说明", "正文")).toThrow();
    expect(() => upsertManagedSkill(skillsDir, "BadName", "说明", "正文")).toThrow();
    expect(() => upsertManagedSkill(skillsDir, "", "说明", "正文")).toThrow();
    expect(existsSync(join(skillsDir, "..", "escape"))).toBe(false);
  });

  test("空 description 或空 content 被拒绝", () => {
    expect(() => upsertManagedSkill(skillsDir, "demo", "  ", "正文")).toThrow();
    expect(() => upsertManagedSkill(skillsDir, "demo", "说明", "   ")).toThrow();
  });

  test("list 忽略点目录与非技能目录", () => {
    upsertManagedSkill(skillsDir, "demo", "说明", "正文");
    mkdirSync(join(skillsDir, ".history"), { recursive: true });
    mkdirSync(join(skillsDir, "no-skill-file"), { recursive: true });
    writeFileSync(join(skillsDir, "README.md"), "x", "utf-8");
    const listed = listManagedSkills(skillsDir);
    expect(listed.map((item) => item.name)).toEqual(["demo"]);
  });

  test("工具 list 与 upsert 走同一份存储并触发 reload", async () => {
    let reloads = 0;
    const tool = createSkillManageTool({ skillsDir, reload: () => { reloads += 1; } });

    const upsert = await tool.execute("call-1", {
      action: "upsert",
      slug: "intel-triage",
      description: "情报分级",
      content: "正文",
    });
    expect(upsert.details?.ok).toBe(true);
    expect(reloads).toBe(1);

    const list = await tool.execute("call-2", { action: "list" });
    expect(list.details?.ok).toBe(true);
    expect(JSON.stringify(list.details)).toContain("intel-triage");

    const read = await tool.execute("call-3", { action: "read", slug: "intel-triage" });
    expect(read.details?.ok).toBe(true);
    expect(JSON.stringify(read.content)).toContain("正文");
  });

  test("工具对非法 action 与非法 slug 返回 isError", async () => {
    const tool = createSkillManageTool({ skillsDir });
    const badAction = await tool.execute("call-1", { action: "explode" });
    expect(badAction.isError).toBe(true);
    const badSlug = await tool.execute("call-2", { action: "read", slug: "../etc/passwd" });
    expect(badSlug.isError).toBe(true);
  });
});
