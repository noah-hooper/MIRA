import { build } from "esbuild";
import { cp, mkdir, readFile, writeFile, readdir } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import path from "node:path";
const root = fileURLToPath(new URL("../", import.meta.url)),
  output = path.join(root, "../web");
await mkdir(output, { recursive: true });
for (const name of [
  "index.html", "reference.html", "reference.js", "reference.css", "reference.json.gz", "proof-pdf.mjs",
  "style.css",
  "fonts",
  "grh",
  "licenses",
  "vendor",
  "icon.png",
  "lean-wordmark.svg",
  "proof.json",
  "states.json",
  "checks.json",
]) {
  await cp(path.join(root, "web", name), path.join(output, name), {
    recursive: true,
  });
}
await build({
  entryPoints: [path.join(root, "web/app.js")],
  outfile: path.join(output, "app.js"),
  bundle: true,
  format: "esm",
  target: "es2022",
  legalComments: "eof",
  minify: true,
});
const lock = JSON.parse(
    await readFile(path.join(root, "package-lock.json"), "utf8"),
  ),
  notices = [];
for (const [dir, entry] of Object.entries(lock.packages)) {
  if (!dir || entry.dev || entry.optional) continue;
  const files = await readdir(path.join(root, dir));
  const name = files.find((n) => /^license(?:\.|$)/i.test(n));
  if (name)
    notices.push(
      dir.replace(/^node_modules\//, "") +
        " " +
        entry.version +
        "\n\n" +
        (await readFile(path.join(root, dir, name), "utf8")),
    );
}
await writeFile(
  path.join(output, "licenses", "Editor-dependencies.txt"),
  notices.join("\n\n"),
);
console.log("Built embedded MIRA desktop interface.");
