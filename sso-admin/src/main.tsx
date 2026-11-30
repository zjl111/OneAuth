import React, { useEffect, useState } from 'react';
import ReactDOM from 'react-dom/client';
import { RouterProvider } from 'react-router-dom';
import { App as AntdApp } from 'antd';
import 'antd/dist/reset.css';
import './styles/global.css';
import { router } from './router';
import ThemeProvider from './components/ThemeProvider';
import AuthMonitor from './components/AuthMonitor';
import AuthActivityTracker from './components/AuthActivityTracker';
import { useAuthStore } from './store/authStore';

function SessionBootstrap({ children }: { children: React.ReactNode }) {
  const loadProfile = useAuthStore((s) => s.loadProfile);
  const [ready, setReady] = useState(false);

  useEffect(() => {
    // 后端 end_session 已清 SSO Cookie；避免用旧 JWT 恢复 profile，直接清 SPA 登录态。
    if (window.location.pathname === '/oauth/logout') {
      useAuthStore.getState().clear();
      setReady(true);
      return;
    }
    loadProfile().finally(() => setReady(true));
  }, [loadProfile]);

  if (!ready) return null;
  return <>{children}</>;
}

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <ThemeProvider>
      <AntdApp>
        <SessionBootstrap>
          <AuthActivityTracker />
          <AuthMonitor />
          <RouterProvider router={router} />
        </SessionBootstrap>
      </AntdApp>
    </ThemeProvider>
  </React.StrictMode>
);
