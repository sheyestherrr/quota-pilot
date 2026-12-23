import { useState } from "react";
import { connect, type Connection } from "../api";
import { errorText, t } from "../i18n";
import { Logo } from "./icons";
import { LanguageSwitch } from "./LanguageSwitch";
import { Skeleton } from "./ui";

/** Shown until the dashboard is connected. The key is asked for only when none can be found in this browser. */
export function ConnectionNotice({ connection }: { connection: Connection }) {
  const [key, setKey] = useState("");
  if (connection.status !== "failed") {
    return (
      <main className="notice" aria-label={t("Connecting to CPA")}>
        <div className="panel notice-card"><Skeleton rows={3} /></div>
      </main>
    );
  }
  const signIn = connection.error.status === 401;
  // Inside CPA's panel, leave the frame; in a tab of its own, keep this page so it can open by itself.
  const target = window.top === window ? "_blank" : "_top";
  return (
    <main className="notice">
      <div className="panel notice-card">
        <div className="brand" style={{ padding: 0 }}>
          <span className="brand-mark"><Logo /></span>
          <div>
            <div className="brand-name">Quota Pilot</div>
            <div className="brand-sub">{t("CLIProxyAPI plugin")}</div>
          </div>
          <span className="spacer" />
          <LanguageSwitch />
        </div>
        <h1>{signIn ? t("Management key required") : t("Could not connect to CPA")}</h1>
        <p role="alert">{errorText(connection.error)}</p>
        {signIn && (
          <form className="field" onSubmit={(e) => { e.preventDefault(); if (key.trim()) void connect(key.trim()); setKey(""); }}>
            <label htmlFor="management-key">{t("Management key")}</label>
            <input id="management-key" className="input" type="password" autoComplete="current-password" required value={key}
              aria-describedby="management-key-help" onChange={(e) => setKey(e.target.value)} />
            <span id="management-key-help" className="hint">
              {t("The password of the management page (CPA or CPAMP) at this address. Once accepted, it is saved in this browser and not asked for again.")}
            </span>
            <button className="btn primary" type="submit">{t("Save and open")}</button>
          </form>
        )}
        {signIn && <p className="hint">{t("You can also sign in on the management page with “Remember password” (“Remember credential” in CPAMP) selected. This dashboard then opens automatically.")}</p>}
        <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
          {signIn && <a className="btn" href="/management.html" target={target} rel="noopener">{t("Open the management page")}</a>}
          <button className="btn" type="button" onClick={() => void connect()}>{t("Retry")}</button>
        </div>
      </div>
    </main>
  );
}
