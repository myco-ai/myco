/** Official OpenAI-compatible chat endpoints. Suggestions are editable, never applied on load. */
export const voiceModelPresets = [
  { id: "doubao", name: "Doubao · Volcano Ark", base: "https://ark.cn-beijing.volces.com/api/v3", models: ["doubao-seed-2-0-mini-260428"], docs: "https://www.volcengine.com/docs/82379/1399008" },
  { id: "deepseek", name: "DeepSeek", base: "https://api.deepseek.com", models: ["deepseek-flash", "deepseek-v4-pro"], docs: "https://api-docs.deepseek.com/" },
  { id: "kimi", name: "Kimi", base: "https://api.moonshot.cn/v1", models: ["kimi-k3.1-pro"], docs: "https://platform.kimi.com/docs/get-api-key" },
  { id: "glm", name: "GLM", base: "https://open.bigmodel.cn/api/paas/v4", models: ["glm-5.3"], docs: "https://docs.bigmodel.cn/cn/guide/develop/openai/introduction" },
  { id: "openrouter", name: "OpenRouter", base: "https://openrouter.ai/api/v1", models: ["openai/gpt-4o-mini"], docs: "https://openrouter.ai/docs/quickstart" },
  { id: "openai", name: "OpenAI", base: "https://api.openai.com/v1", models: ["gpt-4o-mini"], docs: "https://platform.openai.com/docs/api-reference/chat" },
] as const;
export function voicePresetForURL(url: string): string {
  return voiceModelPresets.find((p) => p.base === url.trim().replace(/\/+$/, ""))?.id || "custom";
}
/** Custom preserves both fields. Choosing a vendor is the only operation that fills them. */
export function applyVoicePreset(id: string, base: string, model: string) {
  const p = voiceModelPresets.find((p) => p.id === id);
  return p ? { base: p.base, model: p.models[0] } : { base, model };
}
