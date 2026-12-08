import catalog from "../../design/components.json";

/** The clients each parity tier (#2796) draws a component on. A web+link component is drawn
 *  on the web only: the Mac shows a link to it. Keep in step with GallerySnapshotTests.tierClients. */
export const tierClients: Record<string, readonly string[]> = {
  core: ["mac", "remote", "web"],
  "mac+web": ["mac", "web"],
  "web+link": ["web"],
  mac: ["mac"],
  web: ["web"],
  remote: ["remote"],
};

/** The components that design/components.json lists for the web, by their tier. */
export const webComponents = catalog.components.filter((component) => tierClients[component.tier]?.includes("web"));
