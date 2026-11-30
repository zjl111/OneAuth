import { useEffect } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useAuthStore } from '@/store/authStore';

/** OIDC end_session 的前端收尾页：清 SPA 状态后再跳回 RP。 */
export default function OAuthLogoutPage() {
  const [params] = useSearchParams();

  useEffect(() => {
    useAuthStore.getState().clear();
    const returnTo = params.get('return_to') || '/';
    window.location.replace(returnTo);
  }, [params]);

  return null;
}
