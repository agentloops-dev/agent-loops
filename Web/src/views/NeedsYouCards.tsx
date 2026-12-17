import { useSignal } from "@preact/signals";
import type { VNode } from "preact";
import { liveRequests } from "../model/channelLinks";
import { liveJoins } from "../model/people";
import { liveSignIns } from "../model/signIn";
import { failedRuns } from "../model/approvals";
import { home, smartApprovals } from "../model/sidebar";
import { budgetNotices } from "../model/policyAsks";
import { offerCard, waitingOffers } from "../model/secretOffers";
import { inProject } from "../model/projectPick";
import type { Store } from "../model/store";
import { alone } from "../route";
import { folderKey } from "../model/groups";
import { AchievementCard, newAchievement } from "./AchievementCard";
import { LinkCard } from "./ChannelLinks";
import { JoinCard } from "./JoinRequest";
import { OwnCard, RecoveryKeyCard, RequestCard } from "./LockJoins";
import { OfferCard } from "./SecretOffers";
import { SignInCard } from "./SignInRequests";
import { ReachedBudgetNotice } from "./chat/PolicyStopCard";

export function projectPlaces(store: Store) {
  const held = alone.value;
  const shown = store.shownProject.value;
  return store.hosts.value.flatMap((host) => (store.folders.value[host.id] ?? [])
    .filter((folder) => folder.folder.archivedAt === undefined && (held
      ? host.id === held.host && folderKey(folder.folder.folder) === folderKey(held.folder)
      : inProject(host.id, folder, shown)))
    .map((folder) => ({ host, folder })));
}

function accountRequests(store: Store) {
  const device = store.machineLock.device.value;
  const recovery = store.machineLock.recovery.value;
  const hosts = new Set(projectPlaces(store).map(({ host }) => host.id));
  return {
    joins: liveJoins(store.joinRequests.value),
    offers: waitingOffers(store.secretOffers.value).filter((offer) =>
      hosts.has(offer.machine) || !store.folders.value[offer.machine]?.some((folder) => folder.folder.archivedAt === undefined)),
    signIns: liveSignIns(store.signInRequests.value),
    links: liveRequests(store.linkRequests.value),
    lock: store.machineLock.cards.value,
    device,
    own: device.kind === "asking" || device.kind === "ended" || device.kind === "broken",
    recovery: device.kind === "member" && recovery.kind !== "none" ? recovery : null,
  };
}

export function sessionsNeedsYouCount(store: Store): number {
  const places = projectPlaces(store);
  const hosts = new Set(places.map(({ host }) => host.id));
  const terminal = [...hosts].reduce((count, id) => count + store.terminalRequests(id).length, 0);
  const approvals = smartApprovals(places.map(({ folder }) => ({ folder, approvals: folder.approvals }))).length;
  return terminal + approvals + places.reduce((count, { host, folder }) => {
    const path = folder.folder.folder;
    const represented = failedRuns(folder.approvals);
    for (const request of store.openPersonRequestsIn(host.id, path)) represented.add(request.askedBy as string);
    const sessions = store.folderView(host.id, path).headings.flatMap((heading) => heading.agents);
    return count + store.personRequestsIn(host.id, path).length
      + sessions.filter((agent) => home(agent, false) === "needsYou" && !represented.has(agent.id)).length;
  }, 0);
}

function accountNeedsYouCount(store: Store): number {
  const cards = accountRequests(store);
  return cards.joins.length + cards.offers.filter((offer) => offer.conflict).length + cards.signIns.length
    + cards.links.length + cards.lock.length + Number(cards.recovery !== null)
    + Number(cards.device.kind === "ended" || cards.device.kind === "broken");
}

export function needsYouBadge(store: Store): number {
  return sessionsNeedsYouCount(store) + accountNeedsYouCount(store);
}

export function NeedsYouCards({ store, down, empty }: { store: Store; down: boolean; empty: boolean }) {
  const more = useSignal(false);
  const { joins, offers, signIns, links, lock, device, own, recovery } = accountRequests(store);
  const cards: VNode[] = [
    ...joins.map((request) => <JoinCard key={`join:${request.request}`} store={store} request={request} down={down} />),
    ...Object.keys(budgetNotices.value).map((id) => <li key={`budget:${id}`}><ReachedBudgetNotice id={id} /></li>),
    ...offers.map((offer) => <OfferCard key={`offer:${offerCard(offer)}`} store={store} offer={offer} down={down} />),
    ...signIns.map((request) => <SignInCard key={`sign-in:${request.request}`} store={store} request={request} down={down} />),
    ...(own ? [<OwnCard key="device" store={store} device={device} down={down} />] : []),
    ...(recovery ? [<RecoveryKeyCard key="recovery" store={store} card={recovery} down={down} />] : []),
    ...lock.map((card) => <RequestCard key={`lock:${card.request.request}`} store={store} card={card} down={down} />),
    ...links.map((request) => <LinkCard key={`link:${request.request}`} store={store} request={request} down={down} />),
  ];
  if (newAchievement(store)) cards.push(<li key="achievement"><AchievementCard store={store} inline /></li>);
  const hidden = cards.length - 3;
  if (!cards.length) return empty ? <p class="quiet small needs-you-empty">Nothing needs you now</p> : null;
  return <div class="join-requests">
    <ul>{more.value ? cards : cards.slice(0, 3)}</ul>
    {hidden > 0 && <button type="button" class="link small" aria-expanded={more.value}
      onClick={() => { more.value = !more.value; }}>
      {more.value ? "Show fewer requests" : `${hidden} more ${hidden === 1 ? "request" : "requests"}`}
    </button>}
  </div>;
}
