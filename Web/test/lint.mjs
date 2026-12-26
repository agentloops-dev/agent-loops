// Keeps agent output inert and the page to its own origin (spec 071 FR-030 to FR-032, FR-034;
// research R12). Run by `npm run check` and by CI's web job.
//
// Our own source may not touch an HTML sink or build code from strings. Preact's bundle
// itself holds an `innerHTML` assignment, reached only through `dangerouslySetInnerHTML`,
// which the source rule bans; Chrome's Trusted Types policy (`trusted-types 'none'`) would
// refuse it at run time as well. The built files may not evaluate strings, load from
// another origin, or carry inline script or style.

import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { dirname, join, matchesGlob, normalize, relative } from "node:path";
import { fileURLToPath } from "node:url";

const web = dirname(dirname(fileURLToPath(import.meta.url)));
const failures = [];

function files(folder) {
  if (!existsSync(folder)) return [];
  return readdirSync(folder).flatMap((name) => {
    const path = join(folder, name);
    return statSync(path).isDirectory() ? files(path) : [path];
  });
}

function scan(path, rules, { allowMarked = false } = {}) {
  const text = readFileSync(path, "utf8");
  const lines = text.split("\n");
  for (const [pattern, why] of rules) {
    for (const match of text.matchAll(pattern)) {
      if (allowedURLs.has(match[0])) continue;
      const line = text.slice(0, match.index).split("\n").length;
      // A single, reviewed exception (FR-030–032): the line right above names the issue
      // and why, so an exception is never silent, and it bypasses only `ambient`'s rules,
      // never eval, an HTML sink, or loading code at run time.
      if (allowMarked && lines[line - 2]?.includes(allowExceptionMarker)) continue;
      failures.push(`${relative(web, path)}:${line}: ${why} (${match[0].slice(0, 60)})`);
    }
  }
}

// Namespace names, licence links and a field's example text are strings, never fetched.
const allowedURLs = new Set([
  // Clone Git URL…'s placeholder, the window's own (CloneSheet, #115).
  "https://github.com/owner/repository.git",
  // Help (#1327): the docs site at its own domain (#1549), a link the person opens in a new tab,
  // never fetched by the page.
  "https://docs.agentloops.dev/",
  // The guided DigitalOcean Connect (#6074): DigitalOcean's sign-up, token and billing pages, the
  // same for every person, as the window's; links opened in a new tab, never fetched.
  "https://cloud.digitalocean.com/registrations/new",
  // The guided Coder set-up (#7805), as the window's CoderSetupWords: the deployment field's
  // example, and the callback an admin registers, said in the steps Copy Steps for the Admin copies.
  // Text for the person, never fetched.
  "https://coder.example.com",
  "https://oauth.agentloops.dev/oauth/callback",
  // The guided AWS EC2 set-up (#7804), as the window's AWSSetupWords: AWS's on-demand price page,
  // and the EC2 Console's pages for the provider's region and one instance. Links the person opens
  // in a new tab, never fetched.
  "https://aws.amazon.com/ec2/pricing/on-demand/",
  // The two Console pages are template literals in awsSetup.ts; "$" + "{" keeps biome from taking them for a template here.
  "https://$" + "{region}.console.aws.amazon.com/ec2/home?region=$" + "{region}#InstanceDetails:instanceId=$" + "{instance}",
  "https://$" + "{region}.console.aws.amazon.com/ec2/home?region=$" + "{region}#Instances:",
  // The guided Google Compute Engine set-up (#7803), as the window's GoogleSetupWords: the Google
  // Cloud console, under which the VM's page, the Compute Engine API's page and a check's page sit.
  // Links the person opens in a new tab, or text to copy for an admin, never fetched.
  "https://console.cloud.google.com/",
  "https://cloud.digitalocean.com/account/api/tokens",
  "https://cloud.digitalocean.com/account/billing",
  // Repositories on github.com (#1685): where the person changes which repositories the GitHub
  // App reaches, the same for every person, as the window's; a link opened in a new tab, never fetched.
  "https://github.com/settings/installations",
  // Connect GitHub's personal access token (#3945): Make a Token on GitHub's page, the same for
  // every person, as the window's; a link opened in a new tab, never fetched.
  "https://github.com/settings/tokens/new?description=Agent%20Loops&scopes=repo,codespace",
  // Reports ▸ Value and Work (#2998): an issue's, a PR's or a release's page on GitHub,
  // as the window's, a link the person opens in a new tab, never fetched.
  "https://github.com/",
  // Connect GitLab (#1630): the address field's example, and Make a Token's page with no address,
  // a link the person opens in a new tab, never fetched.
  "https://gitlab.com",
  // Connect Forgejo (#3752): the address field's example, and Make a Token's page with no
  // address, a link the person opens in a new tab, never fetched.
  "https://codeberg.org",
  // Connect Azure DevOps (#3802): Make a Token's page with no organization, a link the person
  // opens in a new tab, never fetched.
  "https://dev.azure.com",
  // The wait card's link to the merge request or issue its arguments name (#3077): a link
  // the person opens in a new tab, never fetched.
  "https://gitlab.com/",
  // A Work page's pipeline line (#3588): a TestFlight build in App Store Connect and a Sentry
  // issue, links the person opens in a new tab, never fetched.
  "https://appstoreconnect.apple.com/apps",
  "https://sentry.io/organizations/",
  // A Cloud Run revision's service in the Google Cloud console (#3654), a link the person opens
  // in a new tab, never fetched.
  "https://console.cloud.google.com/run/detail/",
  // Connect Jira (#3304): Make an API Token's page on Atlassian, a link the person opens in a
  // new tab, never fetched.
  "https://id.atlassian.com/manage-profile/security/api-tokens",
  // Project Settings ▸ Tools ▸ Boards (#3282): the Address field's example text, never fetched.
  "https://github.com/orgs/acme/projects/7",
  // Connect Linear (#1343): the hand-back page, the one origin whose postMessage the page takes.
  "https://oauth.agentloops.dev",
  // Console ▸ Sign-In (#1002): each preset's issuer, as a field's example text; the control plane reads the
  // issuer's discovery document, never the page.
  "https://acme.okta.com",
  "https://login.microsoftonline.com/TENANT-ID/v2.0",
  "https://accounts.google.com",
  "https://sso.example.com",
  "http://www.w3.org/1998/Math/MathML",
  "http://www.w3.org/1999/xhtml",
  "http://www.w3.org/2000/svg",
  "http://www.w3.org/1999/xlink",
  "http://www.w3.org/XML/1998/namespace",
  // The listener's own two origins (#187): the page at the name, and the views' sandbox proxy at
  // the address, which MCP Apps requires be another origin than the page's. Same port, same Mac.
  // biome-ignore lint/suspicious/noTemplateCurlyInString: the source text this lint looks for, not a template
  "http://localhost:${location.port}",
  // biome-ignore lint/suspicious/noTemplateCurlyInString: the source text this lint looks for, not a template
  "http://127.0.0.1:${location.port}",
]);
const strings = [
  [/\beval\s*\(/g, "no eval"],
  [/\bnew\s+Function\b/g, "no new Function"],
  [/\bset(?:Timeout|Interval)\s*\(\s*["'`]/g, "no timers from strings"],
];
const sinks = [
  [/\b(?:inner|outer)HTML\b/g, "no HTML sinks"],
  [/\binsertAdjacentHTML\b/g, "no HTML sinks"],
  [/\bdocument\.write(?:ln)?\b/g, "no document.write"],
  [/\bdangerouslySetInnerHTML\b/g, "no raw HTML through Preact"],
  [/\bcreateContextualFragment\b|\bDOMParser\b/g, "no HTML parsing"],
  [/\bimportScripts\b|\bimport\s*\(\s*[^"'`]/g, "no loading code at run time"],
];
// FR-032: no ambient credential, and nothing but the one WebSocket to talk on. A line
// marked `// lint:allow fetch` just above it may still make one same-origin request with
// no credential of its own (#2235: a refusal's words, read from `/readyz` since a closed
// WebSocket carries none a browser exposes); the comment above that says why.
const allowExceptionMarker = "lint:allow fetch";
const ambient = [
  [/\bdocument\.cookie\b|\bcredentials\s*:/g, "no cookies or ambient credentials"],
  [/\bfetch\s*\(|\bXMLHttpRequest\b|\bsendBeacon\b|\bEventSource\b/g, "no requests but the page's own WebSocket"],
];

for (const path of files(join(web, "src"))) {
  scan(path, [...strings, ...sinks]);
  scan(path, ambient, { allowMarked: true });
  scan(path, [[/https?:\/\/[^\s"'`)]+/g, "no addresses in source; the page reaches only its own origin"]]);
}

for (const path of files(join(web, "dist"))) {
  if (path.endsWith(".js") || path.endsWith(".css")) {
    scan(path, strings);
    const text = readFileSync(path, "utf8");
    for (const match of text.matchAll(/(?:https?:)?\/\/[a-z0-9.-]+\.[a-z]{2,}[^\s"'`)]*/gi)) {
      const url = match[0];
      if (allowedURLs.has(url)) continue;
      // Licence comments name their homes; they are comments, not requests.
      const before = text.lastIndexOf("/*", match.index), after = text.lastIndexOf("*/", match.index);
      if (before > after) continue;
      failures.push(`${relative(web, path)}: an address outside the allowlist (${url.slice(0, 80)})`);
    }
    if (path.endsWith(".css") && /@import|url\(\s*["']?(?:https?:)?\/\//i.test(text)) {
      failures.push(`${relative(web, path)}: CSS may not load from another origin`);
    }
  }
  if (path.endsWith(".html")) {
    const html = readFileSync(path, "utf8");
    for (const tag of html.matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/gi)) {
      if (!/\bsrc\s*=\s*"\/[^"/][^"]*"/.test(tag[0]) || tag[1].trim()) failures.push(`${relative(web, path)}: inline or foreign script`);
    }
    if (/<style\b|\sstyle\s*=|\son[a-z]+\s*=/i.test(html)) failures.push(`${relative(web, path)}: inline style or handler`);
    for (const ref of html.matchAll(/\b(?:src|href)\s*=\s*"([^"]*)"/gi)) {
      if (!ref[1].startsWith("/") || ref[1].startsWith("//")) failures.push(`${relative(web, path)}: ${ref[1]} is not on this origin`);
    }
  }
}

// A file outside Web/ that a test reads is an input of web:test in Web/project.json (#5780).
// Without it, a change to that file alone does not make web:test affected, and a cache hit at
// the old hash is a false pass. A test that reads files (readFileSync) names them as string
// literals, from the repo root or as "../../…"; each literal that names a file or folder
// outside Web/ must match one of the task's inputs. Tests that only use paths as data read no
// file, so they are not checked.
const repo = dirname(web);
const project = JSON.parse(readFileSync(join(web, "project.json"), "utf8"));
const workspace = JSON.parse(readFileSync(join(repo, "nx.json"), "utf8"));
const named = { ...workspace.namedInputs, ...project.namedInputs };
const expand = (input, seen = new Set()) => {
  if (typeof input !== "string" || seen.has(input)) return [];
  if (named[input]) return named[input].flatMap((each) => expand(each, new Set([...seen, input])));
  return input.startsWith("{workspaceRoot}/") ? [input.slice("{workspaceRoot}/".length)] : [];
};
const testInputs = project.targets.test.inputs.flatMap((input) => expand(input));
const literal = /["'`]((?:\.\.\/\.\.\/)?[A-Za-z.][\w.@-]*(?:\/[\w.@-]+)+\/?)["'`]/g;
for (const path of files(join(web, "test"))) {
  if (!path.endsWith(".mjs") || /\/(lint|licences)\.mjs$/.test(path)) continue;
  const text = readFileSync(path, "utf8");
  if (!text.includes("readFileSync")) continue;
  for (const match of text.matchAll(literal)) {
    const read = normalize(match[1].replace(/^\.\.\/\.\.\//, "")).replace(/\/$/, "");
    if (read.startsWith("Web/") || read.startsWith("..") || read.startsWith("node_modules")) continue;
    if (!existsSync(join(repo, read))) continue;
    if (testInputs.some((input) => input === read || matchesGlob(read, input))) continue;
    const line = text.slice(0, match.index).split("\n").length;
    failures.push(`${relative(web, path)}:${line}: reads ${read}, which is not an input of web:test; add "{workspaceRoot}/${read}" to web-test-reads in Web/project.json (#5780)`);
  }
}

if (failures.length) {
  console.error(failures.join("\n"));
  process.exit(1);
}
console.log("lint: src and dist are clean");
