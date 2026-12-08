const isGallery = () => location.hash === "#/gallery" || location.hash === "#/gallery/alert";
const gallery = isGallery();
if (gallery) {
  await import("/gallery-page.js");
} else {
  const stylesheet = document.createElement("link");
  stylesheet.rel = "stylesheet";
  stylesheet.href = "/app.css";
  document.head.append(stylesheet);
  await import("/app.js");
}

addEventListener("hashchange", () => {
  if (gallery !== isGallery() || gallery) location.reload();
});
