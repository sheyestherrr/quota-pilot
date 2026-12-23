import { ApiError, PLUGIN_ID, request } from "./api";
import { msg, t } from "./i18n";
import type { Change, Settings } from "./types";

/** Localizes a validation message from internal/config. */
export function fieldError(message: string): string {
  let m = message.match(/^must be one of (.+)$/);
  if (m) return t("must be one of {values}", { values: m[1] });
  m = message.match(/^(must|priority for an account must) be between (\S+) and (\S+)$/);
  if (m) {
    const range = { min: m[2], max: m[3] };
    return m[1] === "must" ? t("must be between {min} and {max}", range) : t("priority for an account must be between {min} and {max}", range);
  }
  return t(message);
}

export interface Validation {
  valid: boolean;
  changes?: Change[] | null;
  errors?: { field: string; message: string }[] | null;
  generation?: string;
}

export async function validate(patch: Record<string, unknown>): Promise<Validation> {
  try {
    return await request<Validation>("/settings/validate", { method: "POST", body: patch });
  } catch (e) {
    if (e instanceof ApiError && e.status === 422) return e.body as Validation;
    throw e;
  }
}

// CPA retires its own endpoints under /v0/management on 2027-01-01; plugin routes stay.
// The old ones go first while they exist: writing through /v8 converts the whole
// config.yaml to the v8 layout, and CPAMP 1.x does not forward /v8.
const retired = (e: unknown) => e instanceof ApiError && [404, 405, 410].includes(e.status);

/** CPA's own number of retry rounds. */
export async function requestRetry(): Promise<number | undefined> {
  try {
    return (await request<Record<string, number>>("/v0/management/request-retry", { absolute: true }))["request-retry"];
  } catch (e) {
    if (!retired(e)) throw e;
    return request<number>("/v8/management/config/routing/retry/request-retry", { absolute: true });
  }
}

async function save(patch: Record<string, unknown>) {
  try {
    await request(`/v0/management/plugins/${PLUGIN_ID}/config`, { method: "PATCH", body: patch, absolute: true });
  } catch (e) {
    if (!retired(e)) throw e;
    // PATCH merges maps here, which would keep removed aliases and priorities, so write the whole section.
    const path = `/v8/management/config/plugins/configs/${PLUGIN_ID}`;
    try {
      const current = await request<Record<string, unknown>>(path, { absolute: true });
      await request(path, { method: "PUT", body: { ...current, ...patch }, absolute: true });
    } catch (v8) {
      if (!retired(v8)) throw v8;
      throw new ApiError(404, "no_config_api", msg("CPA's configuration interface is not available at this address. Change the setting in config.yaml."));
    }
  }
}

/**
 * Saves settings the way the architecture requires: the plugin validates,
 * CPA persists the change to config.yaml and hot-reloads the plugin, and we
 * wait until the plugin reports the expected configuration generation.
 */
export async function applySettings(patch: Record<string, unknown>): Promise<Validation> {
  const v = await validate(patch);
  if (!v.valid) return v;
  await save(patch);
  const deadline = Date.now() + 15000;
  while (Date.now() < deadline) {
    await new Promise((r) => setTimeout(r, 500));
    try {
      const s = await request<Settings>("/settings");
      if (s.generation === v.generation) return v;
    } catch {
      // The plugin is reloading; keep waiting.
    }
  }
  throw new ApiError(0, "reload_timeout", msg("CPA saved the setting, but the plugin did not report it within 15 seconds. Check CPA's log."));
}
