import { LifeBuoy, LogOut } from "lucide-react";
import { useState } from "react";
import { NavLink, Outlet } from "react-router";

import type { Failure } from "../api/result";
import { PausedBanner } from "../billing/PausedBanner";
import { UpgradeProvider } from "../billing/upgrade";
import { FailureNotice, Wordmark } from "../components";
import { useSession } from "../session";
import { helpCenterUrl, navGroups } from "./nav";
import { ReviewBanner } from "./ReviewBanner";
import { TermsGate } from "./TermsGate";
import { TesterBanner } from "./TesterBanner";
import { TestModeBanner } from "./TestAddresses";

/** The signed-in app: navigation on the side, the page beside it. */
export function AppLayout() {
  const { state, signOut } = useSession();
  const [failure, setFailure] = useState<Failure>();
  const session = state.status === "signed-in" ? state.session : undefined;

  async function onSignOut() {
    setFailure(undefined);
    // RequireSession moves to the sign-in page once the session is gone.
    setFailure(await signOut());
  }

  return (
    <UpgradeProvider>
      <div className="app">
        <aside className="sidebar">
          <NavLink to="/" className="brand-logo">
            <Wordmark size="menu" />
          </NavLink>
          {session && (
            <p className="account" title={session.user.email}>
              {session.account.name}
            </p>
          )}
          <nav aria-label="Main">
            {navGroups().map((g) => (
              <div key={g.label ?? "top"}>
                {g.label && <p className="nav-label">{g.label}</p>}
                <ul>
                  {g.pages.map((p) => (
                    <li key={p.path}>
                      <NavLink to={p.path} end={p.path === "/"}>
                        <p.icon className="nav-icon" size={18} strokeWidth={1.75} aria-hidden="true" />
                        {p.label}
                      </NavLink>
                    </li>
                  ))}
                </ul>
              </div>
            ))}
          </nav>
          <div className="sidebar-foot">
            {session && <p className="muted small email">{session.user.email}</p>}
            <a className="link" href={helpCenterUrl} target="_blank" rel="noopener">
              <LifeBuoy size={16} strokeWidth={1.75} aria-hidden="true" />
              Help{" "}
              <span className="visually-hidden">(opens in a new tab)</span>
            </a>
            <button type="button" className="link" onClick={onSignOut}>
              <LogOut size={16} strokeWidth={1.75} aria-hidden="true" />
              Sign out
            </button>
            <FailureNotice failure={failure} />
          </div>
        </aside>
        <main className="content">
          <PausedBanner />
          <ReviewBanner />
          <TestModeBanner />
          <TesterBanner />
          <TermsGate>
            <Outlet />
          </TermsGate>
        </main>
      </div>
    </UpgradeProvider>
  );
}
