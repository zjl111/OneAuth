import { useEffect, useRef } from 'react';
import { authApi } from '@/api/auth';
import { useAuthStore } from '@/store/authStore';

const HEARTBEAT_INTERVAL_MS = 60_000;

/** 仅在真实用户输入后发送节流心跳，避免页面后台轮询延长登录态。 */
export default function AuthActivityTracker() {
  const lastHeartbeatAt = useRef(0);

  useEffect(() => {
    const onInteraction = () => {
      const { accessToken } = useAuthStore.getState();
      if (!accessToken) return;

      const now = Date.now();
      if (now - lastHeartbeatAt.current < HEARTBEAT_INTERVAL_MS) return;
      lastHeartbeatAt.current = now;
      void authApi.activity().catch(() => undefined);
    };

    const passiveCapture: AddEventListenerOptions = { capture: true, passive: true };
    window.addEventListener('pointerdown', onInteraction, true);
    window.addEventListener('keydown', onInteraction, true);
    window.addEventListener('wheel', onInteraction, passiveCapture);
    window.addEventListener('touchstart', onInteraction, passiveCapture);
    window.addEventListener('scroll', onInteraction, passiveCapture);

    return () => {
      window.removeEventListener('pointerdown', onInteraction, true);
      window.removeEventListener('keydown', onInteraction, true);
      window.removeEventListener('wheel', onInteraction, true);
      window.removeEventListener('touchstart', onInteraction, true);
      window.removeEventListener('scroll', onInteraction, true);
    };
  }, []);

  return null;
}
