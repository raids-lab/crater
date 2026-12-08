import assert from "node:assert/strict";
import { test } from "node:test";

import { createChatRoutes } from "../routes/chat.js";
import { selectSkill } from "../skills/select.js";
import { resolveAccessibleTools, type ToolAccess } from "../tools/access.js";
import { selectSkillTools } from "../tools/registry.js";
import { buildCapabilityContract } from "./capability-contract.js";
import {
  capabilityScenarios,
  listCapabilityScenarios,
} from "./capability-scenarios.js";

const config = {
  port: 8000,
  internalToken: "agent-integration-fixture-token",
  backendInternalURL: "http://127.0.0.1:1",
};
const enabled: ToolAccess = {
  activeAccount: true,
  accountStatistics: true,
  billing: true,
  nodes: true,
  monitoring: true,
  storage: true,
  fileMetadata: true,
  tensorboard: true,
  platformPolicies: true,
};

void test("scenario prerequisites are registered and welcome entries use exactly the contract's permitted tools", async () => {
  const app = createChatRoutes(config);
  for (const identity of ["user", "admin"] as const) {
    const access = {
      ...enabled,
      billing: identity === "admin",
      accountStatistics: identity === "admin",
    };
    const skill = selectSkill(identity);
    const names = resolveAccessibleTools(
      skill.activeTools,
      identity,
      access,
      true,
    );
    const tools = selectSkillTools(names, config, "fixture", identity);
    const pageRoute = `/${identity === "admin" ? "admin" : "portal"}/more/orders/`;
    const response = await app.request("/capabilities", {
      method: "POST",
      headers: {
        Authorization: `Bearer ${config.internalToken}`,
        "X-Crater-Agent-Context": "fixture",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({
        identityScope: identity,
        toolAccess: access,
        locale: "zh",
        pageRoute,
      }),
    });
    assert.equal(response.status, 200);
    const expected = listCapabilityScenarios(
      Object.keys(tools),
      "zh",
      pageRoute,
    );
    assert.deepEqual(await response.json(), expected);
    assert.equal(expected[0]?.id, "approvals");
    assert.deepEqual(
      expected.map(({ id }) => id).sort(),
      listCapabilityScenarios(Object.keys(tools), "zh")
        .map(({ id }) => id)
        .sort(),
    );
    const prompt = buildCapabilityContract(skill, Object.keys(tools));
    for (const scenario of expected) {
      assert.ok(prompt.includes(scenario.description));
      assert.ok(prompt.includes(scenario.example));
    }
    const IDs = expected.map(({ id }) => id);
    assert.equal(IDs.includes("admin"), identity === "admin");
    assert.equal(IDs.includes("billing"), identity === "admin");
    assert.equal(IDs.includes("accountStats"), identity === "admin");
    assert.ok(IDs.includes("approvals"));
    assert.equal(IDs.includes("tensorboard"), identity === "user");
    assert.ok(IDs.includes("platformPolicies"));
    assert.ok(!IDs.includes("forms"));
    assert.ok(
      expected.every(
        (scenario) => !/\b(?:get|list)_[a-z_]+\b/.test(scenario.example),
      ),
    );
  }
  const formSkill = selectSkill("user", {
    route: "/portal/more/orders",
    action: "assist-form",
    title: "Job approval request",
    prompt: "Draft an order",
    form: {
      instanceId: "952a81db-430d-43e0-8ff8-b6925acf5f5a",
      capabilityId: "approval.job-request",
      schemaVersion: 1,
      title: "Job approval request",
      fields: [{ path: "hours", label: "Hours", valueType: "number" }],
      currentValues: {},
    },
  });
  const userAndAdmin = new Set([
    ...formSkill.activeTools,
    ...selectSkill("admin").activeTools,
  ]);
  for (const scenario of capabilityScenarios) {
    assert.ok(
      scenario.requires.every((name) => userAndAdmin.has(name)),
      scenario.id,
    );
  }
  const formNames = resolveAccessibleTools(
    formSkill.activeTools,
    "user",
    enabled,
    true,
  );
  assert.equal(
    listCapabilityScenarios(formNames, "en", "/portal/more/orders")[0]?.id,
    "forms",
  );
  const ids = (pageRoute: string) =>
    listCapabilityScenarios(formNames, "en", pageRoute).map(({ id }) => id);
  assert.ok(
    ids("/portal/data/datasets/downloads/8").indexOf("downloads") <
      ids("/portal/data/datasets/downloads/8").indexOf("training"),
  );
  assert.ok(
    ids("/portal/data/datasets/8").indexOf("training") <
      ids("/portal/data/datasets/8").indexOf("downloads"),
  );
});

void test("permission- and feature-disabled tools cannot advertise or execute in the resolved registry", () => {
  const access = {
    ...enabled,
    activeAccount: false,
    accountStatistics: false,
    fileMetadata: false,
    monitoring: false,
    billing: false,
    tensorboard: false,
  };
  const selected = resolveAccessibleTools(
    selectSkill("user").activeTools,
    "user",
    access,
    true,
  );
  for (const name of [
    "list_jobs",
    "get_job_detail",
    "find_job_by_pod",
    "get_billing_summary",
    "list_storage_files",
    "get_gpu_utilization",
    "list_admin_users",
    "get_account_resource_usage",
    "list_tensorboards",
    "get_tensorboard_source_config",
  ]) {
    assert.ok(!selected.includes(name), name);
  }
  const expected: string[] = listCapabilityScenarios(
    selected,
    "ko",
    "/admin/statistics",
  ).map((scenario) => scenario.id);
  for (const id of [
    "jobs",
    "billing",
    "files",
    "accelerators",
    "admin",
    "accountStats",
    "tensorboard",
  ]) {
    assert.ok(!expected.includes(id), id);
  }
  assert.ok(expected.includes("approvals"));
});
