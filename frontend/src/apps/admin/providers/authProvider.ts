import { createLogger } from "@core/logger/logger";
import { UserManager, UserManagerSettings } from "oidc-client-ts";
import { AuthProvider } from "react-admin";

const log = createLogger("Auth");

// React Admin registers a dedicated `/auth-callback` route that runs
// `authProvider.handleCallback()`. Redirecting to the app root (`/`) would only
// render the admin UI, which does not process the `?code=` parameter.
const AUTH_CALLBACK_PATH = "/auth-callback";

let userManager: UserManager | null = null;
let activeCallbackPromise: Promise<void> | null = null;

export const buildOidcSettings = (
  authority: string,
  clientId: string,
  origin: string = globalThis.location.origin,
): UserManagerSettings => ({
  authority,
  client_id: clientId,
  redirect_uri: `${origin}${AUTH_CALLBACK_PATH}`,
  post_logout_redirect_uri: `${origin}/`,
  response_type: "code",
  scope: "openid profile email",
});

export const configureOidc = (authority: string, clientId: string) => {
  userManager = new UserManager(buildOidcSettings(authority, clientId));
};

export const authProvider: AuthProvider = {
  login: () => {
    if (!userManager) throw new Error("OIDC not configured");
    return userManager.signinRedirect();
  },

  handleCallback: async () => {
    if (!userManager) throw new Error("OIDC not configured");

    if (activeCallbackPromise) {
      return activeCallbackPromise;
    }

    activeCallbackPromise = userManager
      .signinRedirectCallback()
      .then(() => {})
      .catch((error) => {
        log.error("Authentication error in callback:", error);
        throw error instanceof Error ? error : new Error(String(error));
      })
      .finally(() => {
        activeCallbackPromise = null;
      });

    return activeCallbackPromise;
  },

  checkAuth: async () => {
    if (!userManager) throw new Error("OIDC not configured");

    const user = await userManager.getUser();
    if (!user || user.expired) {
      throw new Error("User not authenticated or token expired");
    }
  },

  checkError: async (error) => {
    if (error.status === 401 || error.status === 403) {
      throw new Error("Unauthorized API access");
    }
  },

  logout: async () => {
    if (!userManager) return;

    try {
      const user = await userManager.getUser();
      if (user) {
        await userManager.signoutRedirect();
      } else {
        await userManager.removeUser();
      }
    } catch (error) {
      if (
        error instanceof Error &&
        error.message.includes("No end session endpoint")
      ) {
        log.warn(
          "IdP does not support end session endpoint, clearing local data.",
        );
        await userManager.removeUser();
      } else {
        throw error instanceof Error ? error : new Error(String(error));
      }
    }
  },

  getIdentity: async () => {
    if (!userManager) throw new Error("OIDC not configured");

    const user = await userManager.getUser();
    if (user?.profile) {
      return {
        id: user.profile.sub,
        fullName: user.profile.name || user.profile.preferred_username,
        avatar: user.profile.picture,
      };
    }
    throw new Error("No identity profile found");
  },

  getPermissions: async () => {
    if (!userManager) return [];

    const user = await userManager.getUser();
    return user ? user.profile.roles : [];
  },
};

export const getAccessToken = async (): Promise<string | null> => {
  if (!userManager) return null;
  const user = await userManager.getUser();
  return user && !user.expired ? user.access_token : null;
};
