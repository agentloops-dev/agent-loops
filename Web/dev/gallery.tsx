import { render } from "preact";
import { useLayoutEffect, useRef } from "preact/hooks";
import catalog from "../../design/components.json";
import { samples } from "./samples";

const components = catalog.components.filter((component) => component.web.symbol);
const slug = (name: string) => name.toLowerCase().replaceAll(" ", "-");
const app = document.getElementById("app")!;
const query = new URLSearchParams(location.search);
const theme = query.get("theme") === "dark" ? "dark" : "light";

function Sample({ name, state }: { name: string; state: string }) {
  const preview = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const control = preview.current?.querySelector("button, input");
    if (state === "hover") control?.setAttribute("data-gallery-hover", "");
    if (state === "pressed") control?.setAttribute("data-gallery-active", "");
    if (state === "focused") control?.setAttribute("data-gallery-focus", "");
  }, [state]);
  return <div class="gallery-sample">
    <h3>{state}</h3>
    <div class="gallery-preview" ref={preview}>
      {name === "Alert"
        ? <iframe title="Open alert" src={`/?theme=${theme}#/gallery/alert`} />
        : samples[name]!(state)}
    </div>
  </div>;
}

function Gallery() {
  return <main class="gallery">
    <header>
      <h1>Component gallery</h1>
      <nav aria-label="Appearance">
        <a href="/?theme=light#/gallery" aria-current={theme === "light" ? "page" : undefined}>Light</a>
        <a href="/?theme=dark#/gallery" aria-current={theme === "dark" ? "page" : undefined}>Dark</a>
      </nav>
    </header>
    {components.map(({ name, states }) => (
      <section class="gallery-entry" data-gallery-entry={slug(name)} key={name}>
        <h2>{name}</h2>
        <div class="gallery-samples">{states.map((state) => <Sample key={state} name={name} state={state} />)}</div>
      </section>
    ))}
  </main>;
}

const preview = location.hash === "#/gallery/alert";
const stylesheet = document.createElement("link");
stylesheet.rel = "stylesheet";
stylesheet.href = `/gallery-${theme}.css`;
document.head.append(stylesheet);
document.documentElement.style.colorScheme = theme;
document.title = preview ? "Alert preview" : "Component gallery";
if (preview) {
  render(samples.Alert!("open"), app);
} else {
  for (const { name } of components) {
    if (!samples[name]) throw new Error(`Add a gallery sample for ${name}`);
  }
  render(<Gallery />, app);
}
