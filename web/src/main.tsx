import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { Snow } from "./Snow";
import { savedTheme, showTheme } from "./theme";
import "./styles.css";
import "./themes.css";

// Before the first render, so the page never shows another theme first.
showTheme(savedTheme());

const rootEl = document.getElementById("root");
if (!rootEl) {
  throw new Error("Missing #root element");
}

createRoot(rootEl).render(
  <StrictMode>
    <Snow />
    <App />
  </StrictMode>
);
