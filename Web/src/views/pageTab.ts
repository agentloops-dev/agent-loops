import { routeHash } from "../route";
import { pageRoute, type NavPage, type NavSection } from "../model/nav";
import type { MenuItem } from "./ContextMenu";

/**
 * The address a sidebar row opens in a new tab (#7255), as the Mac's Open in New Window on a sidebar item: the row not
 * chosen, its page; chosen, the page this tab is at now (an issue's page, not Issues).
 */
export function pageTabURL(section: Exclude<NavSection, "overview">, p: NavPage, chosen: boolean,
                           page: { pathname: string; search: string; hash: string } = location): string {
  return page.pathname + page.search + (chosen ? page.hash : routeHash(pageRoute(section, p)));
}

/** A sidebar row's menu (#7255): Open in New Tab. */
export function pageTabItems(section: Exclude<NavSection, "overview">, p: NavPage, chosen: boolean): MenuItem[] {
  return [{ label: "Open in New Tab", help: `Open ${p.title} in a new browser tab`,
            run: () => { window.open(pageTabURL(section, p, chosen), "_blank", "noopener"); } }];
}
