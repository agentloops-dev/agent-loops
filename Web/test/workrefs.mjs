// A session's fields from the words its labels had before #9848: "lead" is the lead persona,
// #n an issue ref, P#n a pull request ref, a tracker key (ENG-5) an issue ref with that key.
export function fromWords(words) {
  const worksOn = [];
  let persona;
  for (const w of words) {
    if (w === "lead") { persona = "lead"; continue; }
    const pr = /^P#(\d+)$/.exec(w), issue = /^#(\d+)$/.exec(w), key = /^[A-Z]+-\d+$/.test(w);
    if (!pr && !issue && !key) continue;
    const ref = { key: { provider: key ? "linear" : "github", instance: key ? "linear.app" : "github.com", scopeKind: key ? "workspace" : "repository",
      scopeID: key ? "acme" : "alexec/Agents", itemKind: pr ? "pullRequest" : "issue", itemID: pr?.[1] ?? issue?.[1] ?? w }, ...key ? { itemKey: w } : {} };
    worksOn.push({ ref, owner: "agent", addedAt: 0 });
  }
  return { worksOn, ...persona ? { persona } : {} };
}
