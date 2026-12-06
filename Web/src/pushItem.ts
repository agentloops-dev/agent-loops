// What the service worker shows for one Web Push (#1486), apart from it so a test can read it.
import { reachedBudget } from "./model/policyAsks";
import { askForMoreTitle } from "./model/policyLayers";
import type { ControlPushItem } from "./protocol/generated";

/** The notification for one push: the need's words, or only that an agent needs the person. One a need; data.open is where a click goes. */
export function notificationFor(item: ControlPushItem): { title: string; options: NotificationOptions } {
  const headline = item.headline;
  const title = headline ? headline.h2 || headline.h1 || "Dragon Rider" : "Dragon Rider";
  const body = headline ? headline.h3 : "An agent needs you";
  // A machine's notice (#3682) opens the machines: the push does not say which host sent it.
  const notice = "notice" in item.needID ? item.needID.notice : "";
  const budget = reachedBudget(notice);
  const open = budget ? `/?budgetNotice=${encodeURIComponent(notice)}`
    : notice.startsWith("disk:") ? "/#/machines/machines" : "/";
  const options = { body, tag: `need:${JSON.stringify(item.needID)}`, silent: !item.alert,
    icon: "/assets/icon-192.png", data: { open },
    ...(budget ? { actions: [{ action: "budget-ask", title: askForMoreTitle }] } : {}) };
  return { title, options };
}
