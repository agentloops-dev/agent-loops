// A file an agent showed that the person has not looked at (#1802): FileToSeeWords
// (Shared/UI/FileToSeeWords.swift), said the same here. A mark on the row, as unread is:
// never a group, never in the tab's title. The daemon clears agent.fileToSee once it is read.
import MarkdownIt, { type Token } from "markdown-it";
import type { Agent } from "../protocol/generated";
import { continueLine } from "./continueWhenBack";

const markdown = new MarkdownIt();
// The preview uses the label only. No destination can become a link.
markdown.validateLink = () => true;

function inlineWords(tokens: readonly Token[]): string {
  return tokens.map((token) => {
    switch (token.type) {
      case "text":
      case "code_inline":
        return token.content;
      case "softbreak":
      case "hardbreak":
        return " ";
      case "image":
        return inlineWords(token.children ?? []);
      default:
        return "";
    }
  }).join("");
}

function reportText(message: string): string {
  return markdown.parse(message, {}).flatMap((token) => {
    if (token.type === "inline") return [inlineWords(token.children ?? [])];
    if (token.type === "fence" || token.type === "code_block") return token.content.split(/\r?\n/);
    return [];
  }).map((line) => line.trim()).filter(Boolean).join(" ");
}

/** "File to see: report.md", or null for a session with nothing to see. */
export function fileToSeeLine(agent: Agent): string | null {
  const path = agent.fileToSee?.path;
  if (!path) return null;
  return `File to see: ${path.split("/").pop() ?? path}`;
}

/**
 * The row's grey line in the report's place (FileToSeeWords.reportLine): the file to see while it
 * is unseen, then when a paused chat continues (#1859), then the report. In words, because a touch screen has no hover for the mark's title (#1873).
 */
export function reportLine(agent: Agent): string | null {
  return fileToSeeLine(agent) ?? continueLine(agent) ?? (agent.report ? reportText(agent.report.message) : null);
}

/** The sidebar row's second line when the agent has written none (SessionRowLine, #8914): it holds the row's height. */
export const sessionRowPlaceholder = "–";
