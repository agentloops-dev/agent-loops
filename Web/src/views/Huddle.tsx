/**
 * The mark over the empty page of a new session (#987, #10056): the approved Dragon Rider logo, which
 * replaced the three Blobs, as the window's and the Remote's `Huddle`. Decorative and still.
 */
export function Huddle({ height = 72 }: { height?: number }) {
  return <img class="huddle" src="/assets/dragon-rider.svg" alt="" aria-hidden="true" height={height} width={height} />;
}
