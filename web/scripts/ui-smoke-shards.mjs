// Keep dependent scenarios together: a shard may only begin at a scenario
// that establishes its own navigation. Weights change cuts, never step order.
export function smokeSteps(source) {
  return {
    labels: [...source.matchAll(/await step\("([^"]+)"/g)].map(m => m[1]),
    independent: new Set([...source.matchAll(/await step\("([^"]+)", async \(\) => \{\n\s*await (?:go|page\.goto|openMember)\(/g)].map(m => m[1])),
  };
}

export function shardCuts(labels, independent, weights, parts) {
  if (!Number.isInteger(parts) || parts < 1) throw Error("Shard count must be a positive integer");
  const before = [0];
  for (const label of labels) before.push(before.at(-1) + (weights[label] ?? 3));
  const cuts = [0];
  for (let k = 1; k < parts; k++) {
    const want = k * before.at(-1) / parts;
    let best = -1;
    for (let at = cuts.at(-1) + 1; at < labels.length; at++) {
      if (!independent.has(labels[at])) continue;
      if (best < 0 || Math.abs(before[at] - want) < Math.abs(before[best] - want)) best = at;
    }
    cuts.push(best < 0 ? labels.length : best);
  }
  return [...cuts, labels.length];
}
