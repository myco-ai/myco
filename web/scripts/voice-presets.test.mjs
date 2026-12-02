import assert from "node:assert/strict";
import { transform } from "esbuild";
import { readFile } from "node:fs/promises";
const { code } = await transform(await readFile(new URL("../src/lib/voice-presets.ts", import.meta.url), "utf8"), { loader: "ts", format: "esm" });
const {voiceModelPresets,voicePresetForURL,applyVoicePreset}=await import(`data:text/javascript;base64,${Buffer.from(code).toString("base64")}`);
const expected={doubao:"https://ark.cn-beijing.volces.com/api/v3",deepseek:"https://api.deepseek.com",kimi:"https://api.moonshot.cn/v1",glm:"https://open.bigmodel.cn/api/paas/v4",openrouter:"https://openrouter.ai/api/v1",openai:"https://api.openai.com/v1"};
for(const p of voiceModelPresets){assert.equal(p.base,expected[p.id]);assert.equal(voicePresetForURL(p.base+"/"),p.id);assert.deepEqual(applyVoicePreset(p.id,"custom","mine"),{base:p.base,model:p.models[0]});assert.ok(p.models.length);}
assert.equal(voicePresetForURL("https://example.com/my/proxy"),"custom");
assert.deepEqual(applyVoicePreset("custom","https://example.com/my/proxy","my-model"),{base:"https://example.com/my/proxy",model:"my-model"});
assert.equal(voicePresetForURL("https://api.openai.com.attacker.example/v1"),"custom");
console.log("Voice model presets passed");
