import { useCallback, useEffect, useRef, useState } from 'react';
import { questApi } from '../services/api';
import { AuthUser, UserSubscription } from '../types';

export type DiscordWebStatus = 'idle' | 'starting' | 'pending' | 'completed' | 'cancelled' | 'error';

interface UseDiscordWebLoginOptions {
  onSuccess: (user: AuthUser, sessionToken: string, subscription: UserSubscription | null) => void;
}

/**
 * Launches the isolated Discord Web login window and polls until token verification completes.
 */
export function useDiscordWebLogin({ onSuccess }: UseDiscordWebLoginOptions) {
  const [webSessionId, setWebSessionId] = useState<string | null>(null);
  const [webStatus, setWebStatus] = useState<DiscordWebStatus>('idle');
  const [webError, setWebError] = useState<string | null>(null);
  const sessionRef = useRef<string | null>(null);
  const onSuccessRef = useRef(onSuccess);
  onSuccessRef.current = onSuccess;

  const cancelWebLogin = useCallback(() => {
    if (sessionRef.current) {
      questApi.cancelDiscordWebLogin(sessionRef.current);
      sessionRef.current = null;
    }
    setWebSessionId(null);
    setWebStatus('idle');
  }, []);

  const startWebLogin = useCallback(async () => {
    cancelWebLogin();
    setWebError(null);
    setWebStatus('starting');
    try {
      const res = await questApi.startDiscordWebLogin();
      sessionRef.current = res.sessionId;
      setWebSessionId(res.sessionId);
      setWebStatus('pending');
    } catch (err: any) {
      setWebStatus('error');
      setWebError(err?.message || 'Không thể mở cửa sổ Discord Web');
    }
  }, [cancelWebLogin]);

  useEffect(() => {
    if (webStatus !== 'pending' || !webSessionId) return;
    let cancelled = false;

    const timer = setInterval(async () => {
      try {
        const st = await questApi.getDiscordWebLoginStatus(webSessionId);
        if (cancelled) return;
        if (st.status === 'completed' && st.account && st.sessionToken) {
          clearInterval(timer);
          sessionRef.current = null;
          setWebSessionId(null);
          setWebStatus('completed');
          onSuccessRef.current(st.account, st.sessionToken, st.subscription ?? null);
        } else if (st.status === 'cancelled') {
          clearInterval(timer);
          sessionRef.current = null;
          setWebSessionId(null);
          setWebStatus('cancelled');
        } else if (st.status === 'error' || st.status === 'expired') {
          clearInterval(timer);
          sessionRef.current = null;
          setWebSessionId(null);
          setWebStatus('error');
          if (st.error) setWebError(st.error);
        }
      } catch {
        // Ignore transient poll errors while user signs in.
      }
    }, 800);

    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [webStatus, webSessionId]);

  useEffect(() => {
    return () => {
      if (sessionRef.current) {
        questApi.cancelDiscordWebLogin(sessionRef.current);
        sessionRef.current = null;
      }
    };
  }, []);

  return {
    webStatus,
    webError,
    startWebLogin,
    cancelWebLogin,
  };
}
