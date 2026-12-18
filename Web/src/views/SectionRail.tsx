import type { Store } from "../model/store";
import { sectionTitle } from "../model/nav";
import { route, routeHash, sectionOf } from "../route";
import { Icon, type IconName } from "./Icon";
import { needsYouBadge } from "./NeedsYouCards";

const items = [
  { section: "agents", title: "Sessions", icon: "message-circle" },
  { section: "work", icon: "square-check" },
  { section: "machines", icon: "server" },
  { section: "reports", icon: "chart-column" },
  { section: "status", icon: "radio" },
] as const satisfies readonly { section: string; title?: string; icon: IconName }[];

export function SectionRail({ store, machines, status }: { store: Store; machines: number; status: { words: string; tone: "warning" | "failure" } | undefined }) {
  const current = sectionOf(route.value);
  return <nav class="section-rail" aria-label="Sections">
    {items.map((item) => {
      const { section, icon } = item;
      const title = "title" in item ? item.title : sectionTitle(section);
      const count = section === "agents" ? needsYouBadge(store) : section === "machines" ? machines : 0;
      const problem = section === "status" ? status : undefined;
      const label = count ? `${title}, ${count} need you` : problem ? `${title}, ${problem.words}` : title;
      return <a key={section} href={routeHash({ nav: section })} class="section-rail-link"
        aria-current={current === section ? "page" : undefined} aria-label={label} title={label}>
        <span class="section-rail-icon">
          <Icon name={icon} />
          {count > 0 && <span class="section-rail-badge" aria-hidden="true">{count > 99 ? "99+" : count}</span>}
          {problem && <span class={`section-rail-dot ${problem.tone}`} aria-hidden="true" />}
        </span>
        <span>{title}</span>
      </a>;
    })}
  </nav>;
}

export function isRailSection(section: string): boolean {
  return items.some((item) => item.section === section);
}
