import { connect, type Connection } from "../api";
import { errorText, t } from "../i18n";
import { Logo } from "./icons";
import { LanguageSwitch } from "./LanguageSwitch";
import { Skeleton } from "./ui";

/** Shown until the dashboard is connected. It never asks for a key: signing in is CPA's job. */
export function ConnectionNotice({ connection }: { connection: Connection }) {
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
            <div className="brand-name">Quota Router</div>
            <div className="brand-sub">{t("CLIProxyAPI plugin")}</div>
          </div>
          <span className="spacer" />
          <LanguageSwitch />
        </div>
        <h1>{signIn ? t("Sign in to CPA first") : t("Could not connect to CPA")}</h1>
        <p role="alert">{errorText(connection.error)}</p>
        {signIn && <p className="muted">{t("Sign in on CPA's management page with “Remember password” selected. This dashboard then opens automatically. Use the same address for both pages.")}</p>}
        <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
          {signIn && <a className="btn primary" href="/management.html" target={target} rel="noopener">{t("Open CPA's management page")}</a>}
          <button className="btn" type="button" onClick={() => void connect()}>{t("Retry")}</button>
        </div>
      </div>
    </main>
  );
}
