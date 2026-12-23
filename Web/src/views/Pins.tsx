// A folder's pinned pages (#159), as the window has them: rows first in the folder's fold,
// dragged among themselves to re-order, and a page in the chat's place, live as the file
// changes. Markdown is the live page an agent's show_file opens. HTML is shown as its source,
// as the files pane shows it here: the page allows no frames and no HTML of its own making
// (its policy), which is what keeps what an agent wrote from running in it. The window and
// the Remote draw it. A pinned ui:// view (#189) is a row the same, and its page is
// PinnedViewPage's.
import { useSignal } from "@preact/signals";
import { useEffect } from "preact/hooks";
import type { Store } from "../model/store";
import { folderKey } from "../model/groups";
import { describe } from "../model/errors";
import type { FileStamp } from "../protocol/generated";
import { go } from "../route";
import { LiveDocument, type OpenPageFile, type PageSource } from "./LiveDocument";
import { isPageFile, pathInFolder } from "../model/pageLink";
import { pathOf } from "./files/paneState";
import { BackToList } from "./BackToList";
import { PinnedViewPage } from "./PinnedViewPage";

type Shown =
  | { kind: "reading" }
  | { kind: "html"; path: string; text: string; stamp: FileStamp }
  | { kind: "problem"; why: string };

export function PinnedPage({ store, host, folder, path, down }: {
  store: Store; host: string; folder: string; path: string; down: boolean;
}) {
  const pin = store.pinOrViewIn(host, folder, path);
  if (pin?.view || path.startsWith("ui://")) {
    return <PinnedViewPage store={store} host={host} folder={folder} path={path} pin={pin} down={down} />;
  }
  return <PinnedFilePage store={store} host={host} folder={folder} path={path} down={down} />;
}

function PinnedFilePage({ store, host, folder, path, down }: {
  store: Store; host: string; folder: string; path: string; down: boolean;
}) {
  const key = `${host}|${folderKey(folder)}`;
  const revision = store.pageRevisions.value[key] ?? 0;
  const pin = store.pinsIn(host, folder).find((p) => p.path === path);
  const isHTML = /\.html?$/i.test(path);
  const shown = useSignal<Shown>({ kind: "reading" });
  const title = pin?.title ?? path.split("/").pop() ?? path;
  const back = <BackToList />;

  const read = (file: string, stamp?: FileStamp) => store.readPage(host, folder, file, stamp);
  // HTML only: Markdown is LiveDocument's to read.
  useEffect(() => {
    if (!isHTML) return;
    let gone = false;
    void (async () => {
      try {
        const was = shown.peek();
        // The stamp held is this page's only: another page's would read as unchanged.
        const r = await read(path, was.kind === "html" && was.path === path ? was.stamp : undefined);
        if (gone || r.kind === "unchanged") return;
        if (r.kind !== "text") { shown.value = { kind: "problem", why: `${path} can't be shown as a page.` }; return; }
        shown.value = { kind: "html", path, text: r.text, stamp: r.stamp };
      } catch (error) {
        if (!gone) shown.value = { kind: "problem", why: missingWords(path, describe(error)) };
      }
    })();
    return () => { gone = true; };
  }, [host, folder, path, revision, pin?.missing]);

  const page: PageSource = {
    read: (stamp) => read(path, stamp),
    write: (written) => store.writePage(host, folder, path, written),
    watch: () => () => {},
    changed: revision,
  };
  // A page in the folder that a link names opens in this one's place, as on the Mac (#5068).
  const inFolder = (file: string) => pathInFolder(file, pathOf(folder));
  const opens: OpenPageFile = {
    takes: (file) => { const page = inFolder(file); return page !== null && isPageFile(page); },
    open: (file) => { const page = inFolder(file); if (page) go({ host, folder, page }); },
  };
  const now = shown.value;
  return (
    <section class="chat pinned-page" aria-label={title}>
      <header class="column-head">{back}
        <div class="pin-head">
          <h1>{title}</h1>
          <span class="small quiet">{path}</span>
        </div>
        {pin
          ? <button disabled={down} onClick={() => { void store.unpin(host, folder, path); go({ host, folder: folder, compose: true }); }}>Unpin</button>
          : <button disabled={down || store.pinsIn(host, folder).length >= 10} onClick={() => void store.pin(host, folder, path)}
              title="Pin this page under the folder">Pin to Folder</button>}
      </header>
      {pin?.missing ? (
        <p class="hint">{missingWords(path, "")}</p>
      ) : !isHTML ? (
        <LiveDocument store={store} host={host} agentID="" path={path} source={page} opens={opens} />
      ) : now.kind === "problem" ? (
        <p class="hint">{now.why}</p>
      ) : now.kind === "reading" || now.path !== path ? (
        <p class="hint">Reading {path}…</p>
      ) : (
        <div class="page-source">
          <p class="quiet small">HTML is shown as its source here, so nothing in it runs. The Mac and the iPhone draw it as a page.</p>
          <pre>{now.text}</pre>
        </div>
      )}
    </section>
  );
}

function missingWords(path: string, why: string): string {
  return /is gone|isn't in|not there/.test(why) || why === ""
    ? `${path} isn't in the folder. It may have been moved or deleted, or be on a branch that hasn't landed.`
    : `${path} can't be read: ${why}`;
}
