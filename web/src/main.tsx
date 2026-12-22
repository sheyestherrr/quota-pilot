import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { connect, followCpa } from "./api";
import { App } from "./App";
import "./styles.css";

followCpa();
void connect();

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
