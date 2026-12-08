import { StrictMode, useState } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import {
  Link,
  Outlet,
  RouterProvider,
  createRootRoute,
  createRoute,
  createRouter,
} from "@tanstack/react-router";
import { greet } from "./api";

function Layout() {
  return (
    <main style={{ fontFamily: "system-ui, sans-serif", maxWidth: 640, margin: "2rem auto", padding: "0 1rem" }}>
      <nav style={{ display: "flex", gap: "1rem", marginBottom: "1.5rem" }}>
        <Link to="/">Home</Link>
        <Link to="/about">About</Link>
      </nav>
      <Outlet />
    </main>
  );
}

function Home() {
  const [name, setName] = useState("amaro");
  const greeting = useQuery({
    queryKey: ["greet", name],
    queryFn: () => greet(name),
    enabled: name !== "",
  });
  return (
    <section>
      <h1>React + TanStack on amaro</h1>
      <label>
        Name{" "}
        <input value={name} onChange={(e) => setName(e.target.value)} aria-label="Name" />
      </label>
      <p data-testid="greeting">
        {greeting.isPending ? "Loading…" : greeting.isError ? greeting.error.message : greeting.data}
      </p>
    </section>
  );
}

function About() {
  return (
    <section>
      <h1>About</h1>
      <p data-testid="about">
        A client-side route: reload this page and amaro serves the app, then TanStack Router renders it.
      </p>
    </section>
  );
}

const rootRoute = createRootRoute({ component: Layout });
const router = createRouter({
  routeTree: rootRoute.addChildren([
    createRoute({ getParentRoute: () => rootRoute, path: "/", component: Home }),
    createRoute({ getParentRoute: () => rootRoute, path: "/about", component: About }),
  ]),
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}

const queryClient = new QueryClient();

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
