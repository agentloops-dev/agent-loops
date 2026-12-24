// The bar of sections at the top of every page (#2141), in place of Workspace | Console | Reports
// (#1804), and every section but the Overview and Agents drawn as the Console was: its list of pages
// on the left, the page open on the right. Below 760 the bar is one menu with the open section's
// name. g then a letter goes to a section, when the focus is not in a field; ⌘K opens the command menu (#4788).
import { askKey, forgeFolders, forgeHosts, loadList, workList } from "../model/workLists";
import type { WorkKind } from "../model/work";
import { useEffect, useState } from "preact/hooks";
import { useSignal } from "@preact/signals";
import { type ComponentChildren } from "preact";
import type { Store } from "../model/store";
import { go, route, sectionOf } from "../route";
import { artifactPolicyPage, gated, groupedPages, machinePages, navPages, openPage, pagesShown, sectionsShown, workTabPages,
  type NavPage, type NavSection, pageRoute, routePageID, railSectionKeys, sectionTitle } from "../model/nav";
import { adminOf, adminsOnly } from "../model/console";
import { hostAnswers } from "../model/capabilities";
import { capacityReasons } from "../model/capacity";
import { ProjectFilter } from "./ProjectFilter";
import { ActivityPageView } from "./Activity";
import { ConsoleSection, MachinesPage, roleProblemOf } from "./ConsoleApp";
import { requestCount } from "./ConsoleRecords";
import { budgetAsks } from "./BudgetAsks";
import { ReportPane, ReportsPage, lensName } from "./Reports";
import { inReportTabs } from "../model/reportTabs";
import { lensAsked, lensTitle } from "../model/reports";
import { BuildsPage } from "./Builds";
import { DeliveryPage } from "./Delivery";
import { WorkList, WorkPage } from "./Work";
import { WorkReleasePage } from "./WorkRelease";
import { WorkNext } from "./WorkNext";
import { WorkDeploysPage } from "./WorkDeploysPage";
import { DocPage, DocsList } from "./Docs";
import { ArtifactsPage } from "./ArtifactsPage";
import { MessagesMail } from "./Messages";
import { MachinePage } from "./MachinePage";
import { runningLineOf } from "../model/machineSessions";
import { machineNeed, machineNeedLine } from "./OfflineStrip";
import { MachinesList } from "./MachinesList";
import { ProjectMachines } from "./ProjectMachines";
import { listedMachines } from "../model/machineList";
import { MachineRow, MakingRow } from "./MachineRow";
import { machineShownStatus } from "../model/machineSetup";
import { deleteMakingQuestion, joinTrustQuestion, type MachineMaking, makingRows, newMachineItems } from "../model/machineRow";
import { holdForMenu, isMenuKey, openContextMenu, type MenuItem } from "./ContextMenu";
import { pageTabItems } from "./pageTab";
import { AddMachineDialog } from "./AddMachineDialog";
import { addMachineWords } from "../model/addMachine";
import { SettingsPage } from "./Settings";
import { SecretsPage } from "./SecretsPage";
import { EnvironmentPage } from "./EnvironmentPage";
import { AccountsPage } from "./AccountsPage";
import { statusHelp, useUserScopeStatus } from "./StatusSecrets";
import { MailListPage, type MailRow } from "./MailListPage";
import { WorkflowPage } from "./WorkflowPage";
import { workflowDot } from "../model/rowDot";
import { findRows, listEmptyWords } from "../model/listPage";
import { inProject } from "../model/projectPick";
import { orderedFolders } from "../model/sidebar";
import { newWorkflowPrompt, workflowKind, workflowListedLive, workflowState, workflowsNewestFirst } from "../model/workflows";
import { offerStart } from "./NewAgent";
import { BackToList } from "./BackToList";
import { PageTitle, PersonMenu, SearchBox } from "./TopBar";
import { pageCrumbs, type Crumb } from "../model/crumbs";
import type { Session } from "../session";
import { ask } from "./MessageKinds";
import { CommandMenu } from "./CommandMenu";
import { Icon, type IconName } from "./Icon";

/** The sections the sidebar opens (#10250): the top bar lists the rest. */
const sidebarSections: ReadonlySet<NavSection> = new Set(["overview", "agents", "work", "machines", "workflows", "reports"]);

function countOf(store: Store, section: NavSection, admin: boolean | null): number {
  if (section === "requests" && admin === true) return requestCount(store);
  // A budget's holder who is not an admin answers Ask for More on Reports ▸ Spend (#5528).
  if (section === "reports" && admin !== true) return budgetAsks(store).length;
  return 0;
}

/** The sections, at the top of every page. */
export function NavBar({ store, session }: { store: Store; session: Session }) {
  const r = route.value;
  const current = sectionOf(r);
  const admin = adminOf(store);
  const shown = sectionsShown(admin, current).filter((section) => !sidebarSections.has(section));
  const name = store.plane.value?.name || "Control plane";
  const menuOpen = useSignal(false);
  // g then a letter: to a section, as a mail app's keys go to a mailbox.
  useEffect(() => {
    let armed = 0;
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (e.metaKey || e.ctrlKey || e.altKey || target?.closest("input, textarea, select, [contenteditable=true]")) return;
      if (e.key === "g") { armed = Date.now(); return; }
      const to = railSectionKeys[e.key];
      if (armed && Date.now() - armed < 1500 && to && sectionsShown(adminOf(store), sectionOf(route.peek())).includes(to)) {
        e.preventDefault();
        go(to === "overview" ? {} : { nav: to });
      }
      armed = 0;
    };
    addEventListener("keydown", onKey);
    return () => removeEventListener("keydown", onKey);
  }, [store]);
  const to = (s: NavSection) => { menuOpen.value = false; go(s === "overview" ? {} : { nav: s }); };
  const item = (s: NavSection) => {
    const count = countOf(store, s, admin);
    return (
      <button key={s} type="button" class={`nav-item${s === current ? " on" : ""}`} aria-current={s === current ? "page" : undefined}
        aria-label={count ? `${sectionTitle(s)}, ${count} waiting` : undefined} onClick={() => to(s)}>
        {sectionTitle(s)}{count > 0 && <span class="sub-app-count" aria-hidden="true">{count}</span>}
      </button>
    );
  };
  return (
    <header class="top-bar">
      <nav class="nav-bar" aria-label="Other pages">
        <button type="button" class="nav-home" onClick={() => to("overview")}>{name}</button>
        <div class="nav-items wide-only">{shown.map(item)}</div>
        <div class="nav-menu narrow-only">
          <button type="button" class="nav-menu-button" aria-expanded={menuOpen.value} onClick={() => { menuOpen.value = !menuOpen.value; }}>
            More <Icon name={menuOpen.value ? "chevron-up" : "chevron-down"} />
            {!menuOpen.value && shown.some((s) => countOf(store, s, admin) > 0) && <span class="sub-app-count" aria-hidden="true">•</span>}
          </button>
          {menuOpen.value && <div class="nav-menu-list">{shown.map(item)}</div>}
        </div>
      </nav>
      <ProjectFilter store={store} />
      <SearchBox store={store} />
      <PersonMenu store={store} session={session} />
      <CommandMenu store={store} />
    </header>
  );
}

function needOf(store: Store, row: Store["hosts"]["value"][number]) {
  const host = row.id;
  return machineNeed(row, store.hostIsOnline(host), store.runtimes.value[host] ?? [],
    store.disk.value[host]?.alarms ?? [], store.capacity.value[host]?.level, capacityReasons(store.capacity.value[host]));
}

export function machinesNeedingYou(store: Store): Set<string> {
  const project = new Set(store.hosts.value.filter((host) => (store.folders.value[host.id] ?? []).some((f) => f.folder.archivedAt === undefined))
    .map((host) => host.id));
  return new Set(store.hosts.value.filter((row) => {
    if (!project.has(row.id) || machineShownStatus(row.setup, store.machineStatusOnline(row.id)).kind !== "online") return false;
    const need = needOf(store, row);
    return !!need && need.kind !== "offline" && need.kind !== "stopped" && need.kind !== "settingUp";
  }).map((row) => row.id));
}

/** A machine row's grey line, in words; null when it says nothing. A quiet row puts it in its `title` (#9839). */
function machineNeedWords(store: Store, host: string): string | null {
  const row = store.hosts.value.find((h) => h.id === host);
  const need = row ? needOf(store, row) : null;
  if (!row) return null;
  // Nothing wrong: how many sessions run, or wait, on it (#5490, #8205), from the count the machine's page reads.
  const counts = store.sessionsByMachine.value[host];
  const status = machineShownStatus(row.setup, store.machineStatusOnline(host));
  const words = status.kind !== "online" ? status.text
    : need ? machineNeedLine(need, row) : runningLineOf({ running: counts?.working ?? 0, waiting: counts?.waiting ?? 0 });
  return words || null;
}

/** A section's list of pages on the left, the page open on the right. */
export function SectionPage({ store, section, down }: {
  store: Store; section: Exclude<NavSection, "overview" | "agents">; down: boolean;
}) {
  const admin = adminOf(store);
  const r = route.value;
  // A page per machine under Machines (#3626).
  const artifactPolicyOn = section === "settings" && admin === true;
  const more = section === "machines" ? machinePages(listedMachines(store.hosts.value), store.macHostID.value)
    : artifactPolicyOn ? [artifactPolicyPage] : [];
  const open = openPage(section, routePageID(section, r, more), admin, more);
  const making = section === "machines" ? makingRows(store.machinesMaking.value, store.providers.list.value, store.hosts.value,
    store.providers.pools.value.map((p) => p.name)) : [];
  const needs = section === "machines" ? machinesNeedingYou(store) : new Set<string>();
  // Work is one page with tabs (#10253): no list of its pages beside it.
  const list = (section === "work" ? [] : pagesShown(section, admin, open?.id, more)).map((page) =>
    page.draw.kind === "machine" && needs.has(page.draw.host) ? { ...page, group: "Needs you" } : page);
  if (needs.size) list.sort((a, b) => Number(b.group === "Needs you") - Number(a.group === "Needs you"));
  const registering = useSignal(false);
  // Quiet rows (#9839): a page is a grey icon and its title, a machine its name and its dot.
  useUserScopeStatus(store, section === "settings");
  // Work shown: the list it opens on read ahead (#4930), from this device's copy and then the machines, so it draws at once;
  // and again when a machine joins or a folder is added (#6152). A list read already for them is not read again.
  const forgeIds = forgeHosts(store).map((h) => h.id);
  const forgeOn = forgeIds.join(",");
  const forgeOnFolders = forgeFolders(store, forgeIds);
  useEffect(() => {
    if (section !== "work" || !forgeOn) return;
    const kind: WorkKind = r.section === "pr" || r.section === "release" ? r.section : "issue";
    const l = workList(kind);
    if (!l.loading.peek() || l.read !== askKey(store, l)) void loadList(store, l);
  }, [section, forgeOn, forgeOnFolders, store.readsUp.value]);
  // Status ▸ Events' grey line reads who waits on each machine that answers; events/changed keeps it.
  const online = store.hosts.value.filter((h) => hostAnswers(h.state)).map((h) => h.id);
  useEffect(() => {
    if (section === "status") void store.loadEventsAll(online);
    // Again when the link opens or the lock changes (#7056): a new tab's first read came before it.
  }, [section, online.join(","), store.readsUp.value]);
  // The Machines header (#3974): its menu has New Machine and registers one. New Machine is also in the sidebar's
  // + (#5447); either opens its sheet (#4634).
  const machinesHead = (group: string) => section === "machines" && group === "Machines";
  // With two or more providers, New Machine names the default, and New Machine on ‹name› opens the sheet on another (#3979).
  useEffect(() => {
    if (section === "machines" && store.providers.list.value === null) void store.providers.load();
  }, [section]);
  const headItems = (): MenuItem[] => [
    ...newMachineItems(store.providers.list.value ?? []).map((item) => ({ label: item.label, run: () => store.newMachine(item.provider) })),
    { label: addMachineWords.menuItem, run: () => { registering.value = true; } },
  ];
  if (section === "machines") {
    // Machines in the Mail layout (#10405): the machines as rows, the picked machine's page beside them, and the
    // all-machines page (bulk start and stop, everyone's machines) when none is picked. No sub-entries.
    const hostOf = (page: NavPage) => (page.draw.kind === "machine" ? page.draw.host : undefined);
    const machineRows: MailRow[] = list.flatMap((page) => {
      const host = hostOf(page);
      const row = host === undefined ? undefined : store.hosts.value.find((h) => h.id === host);
      if (host === undefined || !row) return [];
      const status = machineShownStatus(row.setup, store.machineStatusOnline(host));
      return [{ id: page.id, name: page.title, trailing: status.text, line2: row.platform, preview: machineNeedWords(store, host) ?? "",
        dot: needs.has(host) ? "needs" as const : undefined }];
    });
    const picked = open && hostOf(open) !== undefined ? open.id : undefined;
    return (
      <div class="columns sub-app console one-page" aria-busy={down}>
        <MailListPage title="Machines" rows={machineRows} selected={picked} hasDetail={open !== undefined} select={(id) => go({ nav: section, section: id })}
          emptyTitle="No machines" emptyLine="Add a machine to run sessions on it."
          toolbar={<>
            <div class="mail-toolbar" role="group" aria-label="Machines toolbar">
              <button type="button" class="link" disabled={picked === undefined} onClick={() => go({ nav: section })}>All machines</button>
              <button type="button" class="icon" aria-label="New Machine" title="New Machine" onClick={(e) => openContextMenu(e, headItems())}><Icon name="plus" /></button>
            </div>
            {making.map((row) => <MakingRow key={`making-${row.provider}/${row.workspace}/${row.name}`} row={row}
              join={store.machineJoins.value[`${row.provider}/${row.workspace}`]}
              onDelete={async () => { if (await ask(deleteMakingQuestion(row))) void store.deleteWorkspace(row.provider, row.workspace); }}
              onJoin={() => void joinAsking(store, row)} />)}
          </>}
          detail={open ? <PageView store={store} page={open} down={down} section={section} /> : null} />
        {registering.value && <AddMachineDialog store={store} close={() => { registering.value = false; }} />}
      </div>
    );
  }
  return (
    <div class={`columns sub-app console${list.length > 1 ? "" : " one-page"}`} aria-busy={down}>
      {list.length > 1 && (
        <nav class="folders sub-app-list" aria-label={sectionTitle(section)}>
          {groupedPages(list).map(([group, pages]) => (
            <div key={group} class="sub-app-group">
              {machinesHead(group) ? (
                <h2 class="section-head" onContextMenu={(e) => openContextMenu(e, headItems())}>{group}</h2>
              ) : <h2 class="section-head">{section === "work" ? sectionTitle(section) : group}</h2>}
              {pages.filter((p) => !p.tabOf).map((p) => p.draw.kind === "machine" ? (
                <MachineRow key={p.id} store={store} host={p.draw.host} on={p.id === open?.id}
                  open={() => go({ nav: section, section: p.id })}
                  needsYou={needs.has(p.draw.host)} line={machineNeedWords(store, p.draw.host)} />
              ) : (
                <QuietPageRow store={store} key={p.id} section={section} page={p} on={p.id === (open?.tabOf ?? open?.id)} />
              ))}
              {machinesHead(group) && making
                .map((row) => <MakingRow key={`making-${row.provider}/${row.workspace}/${row.name}`} row={row}
                  join={store.machineJoins.value[`${row.provider}/${row.workspace}`]}
                  onDelete={async () => { if (await ask(deleteMakingQuestion(row))) void store.deleteWorkspace(row.provider, row.workspace); }}
                  onJoin={() => void joinAsking(store, row)} />)}
            </div>
          ))}
        </nav>
      )}
      {open && <PageView store={store} page={open} down={down} section={section} />}
      {registering.value && <AddMachineDialog store={store} close={() => { registering.value = false; }} />}
    </div>
  );
}

/** A page's row under quiet rows (#9836, #9839): a grey icon and the title, no count, no colour, no grey line; trouble
 *  is on the section rail's badge and on the page. Its menu has Open in New Tab (#7255). */
function QuietPageRow({ store, section, page, on }: { store: Store; section: Exclude<NavSection, "overview" | "agents">; page: NavPage; on: boolean }) {
  const items = () => pageTabItems(section, page, on);
  const help = page.draw.kind === "secrets" || page.draw.kind === "accounts" ? statusHelp(store, page.draw.kind) : undefined;
  return (
    <button type="button" class={`sub-app-row quiet-page${on ? " on" : ""}${page.under ? " under" : ""}`} title={help ?? page.title} aria-description={help}
      aria-current={on ? "page" : undefined} onClick={() => go(pageRoute(section, page))}
      onContextMenu={(e) => openContextMenu(e, items())}
      onKeyDown={(e) => { if (isMenuKey(e)) openContextMenu(e, items()); }} {...holdForMenu(items)}>
      <Icon name={pageIcon(page)} class="row-icon" />
      <span class="page-title">{page.title}</span>
    </button>
  );
}

/** Each page's grey icon (#9836), as the Mac's rails: one meaning, one icon (design/icons.json). */
const pageIcons: Readonly<Record<string, IconName>> = {
  docs: "file-text", messages: "messages-square", issue: "circle-dot", pr: "git-pull-request",
  release: "package", next: "zap", autopilot: "history", deploys: "cloud",
  machines: "server", workflows: "workflow", team: "workflow", builds: "hammer", environments: "cloud", audit: "scroll-text",
  requests: "mail", people: "contact", signIn: "lock", runtimes: "cpu", events: "radio", secrets: "key", accounts: "contact",
  environment: "code", features: "sparkles", mcp: "plug", settings: "settings", policy: "shield-check",
  modelAccess: "brain", reportPolicy: "shield-check", artifactPolicy: "package", costCentres: "coins", catalogue: "layout-grid",
  readApi: "code",
};

/** A page's grey icon: its own, a report's chart, else a page. */
export function pageIcon(page: NavPage): IconName {
  return pageIcons[page.id] ?? (page.draw.kind === "report" ? "chart-column" : page.draw.kind === "console" ? "building-2" : "file-text");
}

/** A click on a machine that never joined (#4978): a host key new to the control plane is asked about first. */
async function joinAsking(store: Store, row: MachineMaking): Promise<void> {
  await store.joinMachine(row);
  const join = store.machineJoins.value[`${row.provider}/${row.workspace}`];
  if (!join || !("needsTrust" in join)) return;
  if (await ask(joinTrustQuestion(row, join.needsTrust))) await store.joinMachine(row, join.needsTrust);
  else store.cancelJoin(row);
}

/** One page of a section, in the chat's place: Agents' Live Now and Projects too. */
export function PageView({ store, page, down, section = sectionOfPage(page) }: {
  store: Store; page: NavPage; down: boolean; section?: Exclude<NavSection, "overview">;
}) {
  const admin = adminOf(store);
  if (!gated(page, admin) && page.draw.kind === "activity") return <ActivityPageView store={store} page={page.draw.page} />;
  if (!gated(page, admin) && page.draw.kind === "settings") return <SettingsPage store={store} down={down} />;
  // A page under another (#5178) names that page in its breadcrumb: Reports › Delivery › Builds.
  const parent = page.under ? navPages[section].find((p) => p.id === page.under) : undefined;
  // A tab's list is under Work's one title and its tab bar (#10253); an item's page keeps its own title and trail.
  const tab = section === "work" && workTabPages().some((t) => t.id === page.id);
  // Cost, Velocity, Cycle time and Achievements are one page, Reports, with a tab bar (#10254).
  const reportTab = section === "reports" && inReportTabs(page.id);
  return (
    <Framed title={tab ? sectionTitle("work") : reportTab ? sectionTitle("reports") : page.draw.kind === "report" ? lensTitle(navPages[section].find((p) => p.id === page.tabOf)?.title ?? page.title, lensAsked(route.value.query), lensName.value) : page.title} section={section} parent={parent && { title: parent.title, to: { nav: section, section: parent.id } }}>
      {gated(page, admin) ? <p class="hint">{admin === null ? "Loading…" : roleProblemOf(store) ?? adminsOnly}</p>
        : page.draw.kind === "console" ? <ConsoleSection store={store} id={page.draw.id} down={down} />
        : page.draw.kind === "reportPane" ? <ReportPane store={store} pane={page.draw.pane} down={down} />
        : page.draw.kind === "report" ? <ReportsPage store={store} section={page.draw.section} down={down} />
        : page.draw.kind === "builds" ? <BuildsPage store={store} down={down} />
        : page.draw.kind === "delivery" ? <DeliveryPage store={store} down={down} />
        : page.draw.kind === "machines" ? (<>
          <ProjectMachines store={store} />
          {/* Every machine, with its filters and Start, Stop and Delete for many at once (#5285): the project's list above is the page's. */}
          <h2 class="section-head">All machines</h2><MachinesList store={store} />
          {admin === true && <><h2 class="section-head">Everyone’s machines</h2><MachinesPage store={store} down={down} /></>}
        </>)
        : page.draw.kind === "workflows" ? <AllWorkflows store={store} down={down} />
        // An item of a list Work no longer has (#/work/milestone/<ref>, #3878) opens the Work default's list.
        // Issues, Pull requests and Releases are the Mail layout (#10405): the list stays, the item's page is beside it.
        : page.draw.kind === "work" ? (
          <div class={`mail-page${route.value.item && route.value.section === page.id ? " has-detail" : ""}`}>
            <div class="mail-list"><WorkList key={page.draw.work} store={store} kind={page.draw.work} /></div>
            <div class="mail-detail">{route.value.item && route.value.section === page.id
              ? page.draw.work === "release"
                ? <WorkReleasePage key={route.value.item} store={store} ref={route.value.item} />
                : <WorkPage key={route.value.item} store={store} kind={page.draw.work} ref={route.value.item} />
              : <div class="mail-empty"><p>No {page.title.toLowerCase()} selected</p></div>}</div>
          </div>)
        : page.draw.kind === "machine" ? <MachinePage key={page.draw.host} store={store} host={page.draw.host} />
        : page.draw.kind === "deploys" ? <WorkDeploysPage store={store} />
        : page.draw.kind === "next" ? <WorkNext store={store} />
        // Every secret of the person's (#5257): theirs (#1760), a machine's for one session (#3548) and what agents saved
        // on that machine (#5122), in one list beside the selected one's detail. Settings ▸ You keeps a line to it.
        : page.draw.kind === "secrets" ? <SecretsPage store={store} down={down} />
        // Every outside account of the person's (#5258), in one list beside the selected one's detail.
        : page.draw.kind === "accounts" ? <AccountsPage store={store} down={down} />
        // The plain variables sessions get when their agent starts (#5260): ~/.agents/env and each repo's .agents/env.
        : page.draw.kind === "environment" ? <EnvironmentPage store={store} down={down} />
        : page.draw.kind === "docs" ? (route.value.item
          ? <DocPage key={route.value.item} store={store} docRef={route.value.item} />
          : <DocsList store={store} />)
        : page.draw.kind === "artifacts" ? <ArtifactsPage store={store} />
        : page.draw.kind === "messages" ? <MessagesMail store={store} picked={route.value.item} /> : null}
    </Framed>
  );
}

/** The section a page is in, for its breadcrumb. */
function sectionOfPage(page: NavPage): Exclude<NavSection, "overview"> {
  if (page.draw.kind === "machine") return "machines";
  return (Object.keys(navPages) as NavSection[]).find((s) => navPages[s].includes(page)) as Exclude<NavSection, "overview"> ?? "agents";
}

function Framed({ title, section, parent, children }: { title: string; section: Exclude<NavSection, "overview">; parent?: Crumb | undefined;
  children: ComponentChildren }) {
  const crumbs = pageCrumbs(section, title);
  return (
    <section class="chat activity-page sub-app-page console" aria-label={title}>
      <header class="column-head page-head"><BackToList />
        <PageTitle parts={parent ? [...crumbs.slice(0, -1), parent, ...crumbs.slice(-1)] : crumbs}><h1>{title}</h1></PageTitle></header>
      <div class="scroll">
        <div class="activity-body settings-body">{children}</div>
      </div>
    </section>
  );
}

/** The shown project's workflows on the list page pattern (#10252, epic #10005), as the Mac's Workflows (#10015): Find, a
 * table of Name, Kind (what fires it) and State (On or Off), and + New Workflow…, which fills in an agent's form in the
 * project's folder, as the web has no Project Settings to edit workflows in. A row opens the workflow's page. */
function AllWorkflows({ store, down }: { store: Store; down: boolean }) {
  const shown = store.shownProject.value;
  const folders = orderedFolders(store.hosts.value, store.folders.value, store.macHostID.value)
    .filter(({ host, folder }) => inProject(host.id, folder, shown));
  const here = folders.filter(({ host }) => hostAnswers(host.state));
  const key = here.map(({ host, folder }) => `${host.id}|${folder.folder.folder}`).join(",");
  // Held while the page is open, and let go when it closes, as a folder's fold holds its list (#291).
  useEffect(() => {
    for (const { host, folder } of here) store.holdWorkflows(host.id, folder.folder.folder);
    return () => { for (const { host, folder } of here) store.releaseWorkflows(host.id, folder.folder.folder); };
  }, [key]);
  const [picked, setPicked] = useState<string | undefined>(undefined);
  const [find, setFind] = useState("");
  const entries = here.flatMap(({ host, folder }) => store.folderWorkflows(host.id, folder.folder.folder)
    .filter((s) => s.scope !== "user" && workflowListedLive(s))
    .map((s) => ({ id: `${host.id}\n${folder.folder.folder}\n${s.workflow.workflowID}`, name: s.workflow.name, folderName: folder.name,
      kind: workflowKind(s.workflow), state: workflowState(s), dot: workflowDot(s), lastFiredAt: s.lastFiredAt })));
  // Orange: a failed or missed run, or a file problem, or something that waits on the person.
  const rows: MailRow[] = findRows(workflowsNewestFirst(entries), find).map((r) => ({
    id: r.id, name: r.name, trailing: r.state, line2: r.kind, preview: r.folderName,
    dot: r.dot === "attention" || r.dot === "failed" ? "needs" : undefined,
  }));
  const [pickedHost, pickedFolder, pickedFlow] = (picked ?? "").split("\n");
  const pickedPlace = here.find(({ host, folder }) => host.id === pickedHost && folder.folder.folder === pickedFolder);
  const name = store.shownProjectName.value;
  const start = folders[0];
  const add = start && !down ? () => {
    const why = offerStart(store, start.host.id, start.folder.folder.folder, { prompt: newWorkflowPrompt, worktree: undefined });
    if (why) void ask(why);
  } : undefined;
  return (
    <MailListPage title="Workflows" rows={rows} selected={picked} select={setPicked}
      emptyTitle={find.trim() === "" ? "No workflows" : "No matches"} emptyLine={listEmptyWords("workflows", name, find.trim() !== "")}
      nothingPicked="No workflow selected"
      toolbar={<div class="mail-toolbar" role="group" aria-label="Workflows toolbar">
        <input type="search" placeholder="Find workflows" aria-label="Find workflows" value={find}
          onInput={(e) => setFind((e.currentTarget as HTMLInputElement).value)} />
        <button type="button" class="icon" aria-label="New Workflow…" disabled={!add}
          title={add ? "New Workflow…" : start ? "New Workflow…" : "This project has no folder here"}
          onClick={() => add?.()}><Icon name="plus" /></button>
      </div>}
      detail={pickedPlace && pickedFlow ? (
        <WorkflowPage key={picked} inBar store={store} host={pickedPlace.host.id} folder={pickedPlace.folder.folder.folder}
          folderName={pickedPlace.folder.name} workflowID={pickedFlow} down={down || !store.hostIsOnline(pickedPlace.host.id)} />
      ) : null} />
  );
}
