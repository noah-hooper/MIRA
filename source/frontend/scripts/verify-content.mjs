import { strict as assert } from "node:assert";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
const json = (name) =>
  JSON.parse(readFileSync(new URL("../web/" + name, import.meta.url), "utf8"));
const proof = json("proof.json"),
  states = json("states.json"),
  checks = json("checks.json");
const source = proof.prefix + proof.source + proof.suffix;
const sourceLines = proof.source.split("\n");
const i = sourceLines.findIndex((line) =>
  line.includes("refine discrim_le_zero"),
);
assert(i >= 0);
assert.equal(proof.project, "mathlib-stable");
assert.equal(states.lines.length, sourceLines.length);
const selected =
  states.cards[
    states.lines[i].source[sourceLines[i].indexOf("discrim_le_zero")]
  ];
assert.equal(selected.label, "discrim_le_zero");
assert.match(selected.requires.join(" "), /every value/);
assert.match(selected.gives, /discriminant/i);
assert(
  states.cards.some(
    (c) => c.label === "normSq x" && /squared length/i.test(c.summary || ""),
  ),
);
const record = (text) =>
  checks.find(
    (c) => c.sha256 === createHash("sha256").update(text).digest("hex"),
  );
const rewrite = "  refine discrim_le_zero fun t ↦ ?_";
assert.equal(record(source)?.accepted, true);
assert.equal(
  record(source.replace(rewrite, "  refine discrim_le_zero (fun t => ?_)"))
    ?.accepted,
  true,
);
assert.equal(
  record(source.replace(rewrite, "  exact True.intro"))?.accepted,
  false,
);
assert.match(
  record(source.replace(rewrite, "  exact True.intro")).diagnostics,
  /discrim/,
);
console.log("Verified the published proof, cards, and three Lean check receipts.");
