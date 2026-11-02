import { useEffect, useState } from "react";
import { Navigate, Route, Routes } from "react-router-dom";
import { get, getToken, loadMeta } from "./api";
import { Layout } from "./components/Layout";
import { AgentDetail, Agents } from "./pages/Agents";
import { Audit } from "./pages/Audit";
import { Compose, ComposeDetail, ComposeImport } from "./pages/Compose";
import { ContainerDetail, Containers } from "./pages/Containers";
import { ContainerCreate, ContainerEdit } from "./pages/ContainerForm";
import { Grants } from "./pages/Grants";
import { ImageDetail, Images } from "./pages/Images";
import { Invite } from "./pages/Invite";
import { Login } from "./pages/Login";
import { Settings } from "./pages/Settings";

export function App() {
  const [authed, setAuthed] = useState<boolean | null>(null);
  const [version, setVersion] = useState("dev");

  useEffect(() => {
    loadMeta().then((m) => setVersion(m.version)).catch(() => {});
    if (!getToken()) { setAuthed(false); return; }
    get("/api/admin/me").then(() => setAuthed(true)).catch(() => setAuthed(false));
    const onUnauth = () => setAuthed(false);
    window.addEventListener("dockgate:unauthorized", onUnauth);
    return () => window.removeEventListener("dockgate:unauthorized", onUnauth);
  }, []);

  return (
    <Routes>
      <Route path="/invite/:code" element={<Invite />} />
      <Route path="/*" element={
        authed === null ? <div className="empty">加载中…</div>
          : !authed ? <Login onLogin={() => setAuthed(true)} />
          : <Layout version={version} onLogout={() => setAuthed(false)} />
      }>
        <Route index element={<Navigate to="/containers" replace />} />
        <Route path="containers" element={<Containers />} />
        <Route path="containers/new" element={<ContainerCreate />} />
        <Route path="containers/:id" element={<ContainerDetail />} />
        <Route path="containers/:id/edit" element={<ContainerEdit />} />
        <Route path="compose" element={<Compose />} />
        <Route path="compose/import" element={<ComposeImport />} />
        <Route path="compose/:name" element={<ComposeDetail />} />
        <Route path="images" element={<Images />} />
        <Route path="images/:id" element={<ImageDetail />} />
        <Route path="agents" element={<Agents />} />
        <Route path="agents/:id" element={<AgentDetail />} />
        <Route path="grants" element={<Grants />} />
        <Route path="audit" element={<Audit />} />
        <Route path="settings" element={<Settings />} />
        <Route path="*" element={<Navigate to="/containers" replace />} />
      </Route>
    </Routes>
  );
}
