// Signs a browser context in the way CPA's panel does with "Remember password" on (see src/cpaSession.ts).
export const signIn = (ctx, key) =>
  ctx.addInitScript((managementKey) => {
    const mask = new TextEncoder().encode(`cli-proxy-api-webui::secure-storage|${location.host}`);
    const bytes = new TextEncoder().encode(JSON.stringify({ state: { apiBase: location.origin, managementKey, rememberPassword: true }, version: 0 }));
    localStorage.setItem("cli-proxy-auth", `enc::v2::${btoa(String.fromCharCode(...bytes.map((b, i) => b ^ mask[i % mask.length])))}`);
  }, key);
