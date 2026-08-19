import { importPKCS8, SignJWT } from "jose";
import type { Config } from "./config.ts";

export interface InstallationTokenProvider {
  getInstallationToken(owner: string): Promise<string>;
}

async function defaultSignJwt(
  appId: string,
  pem: string,
  nowMs: number,
): Promise<string> {
  const key = await importPKCS8(pem, "RS256");
  const nowSec = Math.floor(nowMs / 1000);
  return await new SignJWT({})
    .setProtectedHeader({ alg: "RS256" })
    .setIssuedAt(nowSec - 60)
    .setExpirationTime(nowSec + 9 * 60)
    .setIssuer(appId)
    .sign(key);
}

interface CachedToken {
  token: string;
  expiresAtMs: number;
}

export function createAppAuth(
  config: Config,
  deps: {
    fetchImpl?: typeof fetch;
    now?: () => number;
    signJwt?: (appId: string, pem: string, nowMs: number) => Promise<string>;
  } = {},
): InstallationTokenProvider {
  const fetchImpl = deps.fetchImpl ?? fetch;
  const now = deps.now ?? Date.now;
  const signJwt = deps.signJwt ?? defaultSignJwt;
  const cache = new Map<string, CachedToken>();
  const REFRESH_MARGIN_MS = 5 * 60 * 1000;

  return {
    async getInstallationToken(owner: string): Promise<string> {
      const installation = config.installations.find((i) => i.owner === owner);
      if (!installation) {
        throw new Error(
          `No GitHub App installation configured for owner: ${owner}`,
        );
      }

      const cached = cache.get(owner);
      if (cached && cached.expiresAtMs - now() > REFRESH_MARGIN_MS) {
        return cached.token;
      }

      const jwt = await signJwt(
        config.githubAppId,
        config.githubAppPrivateKeyPem,
        now(),
      );
      const response = await fetchImpl(
        `https://api.github.com/app/installations/${installation.installationId}/access_tokens`,
        {
          method: "POST",
          headers: {
            Authorization: `Bearer ${jwt}`,
            Accept: "application/vnd.github+json",
          },
        },
      );
      if (!response.ok) {
        throw new Error(
          `Failed to mint installation token for ${owner}: HTTP ${response.status}`,
        );
      }
      const body = await response.json();
      const token: CachedToken = {
        token: body.token,
        expiresAtMs: Date.parse(body.expires_at),
      };
      cache.set(owner, token);
      return token.token;
    },
  };
}
