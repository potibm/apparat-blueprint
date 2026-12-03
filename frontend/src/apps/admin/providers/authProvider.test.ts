import { describe, it, expect } from "vitest";
import { buildOidcSettings } from "./authProvider";

describe("buildOidcSettings", () => {
  it("redirects to the auth-callback route so React Admin can exchange the code", () => {
    const settings = buildOidcSettings(
      "https://idp.example.com",
      "my-client",
      "https://app.example.com",
    );

    expect(settings.redirect_uri).toBe("https://app.example.com/auth-callback");
    expect(settings.post_logout_redirect_uri).toBe("https://app.example.com/");
    expect(settings.response_type).toBe("code");
    expect(settings.scope).toBe("openid profile email");
  });

  it("defaults the origin to the current location", () => {
    const settings = buildOidcSettings("https://idp.example.com", "my-client");

    expect(settings.redirect_uri).toBe(
      `${globalThis.location.origin}/auth-callback`,
    );
  });
});
