import React, { useEffect, useRef, useState } from 'react';
import { AlertCircle, Loader2 } from 'lucide-react';

declare global {
  interface Window {
    hcaptcha?: {
      render: (container: HTMLElement, params: Record<string, any>) => string | number;
      setData?: (widgetId: string | number, data: { rqdata?: string }) => void;
      reset: (widgetId?: string | number) => void;
      remove?: (widgetId: string | number) => void;
    };
  }
}

interface HCaptchaWidgetProps {
  sitekey: string;
  rqdata?: string;
  onVerify: (token: string) => void;
  onError?: (msg: string) => void;
}

let hcaptchaScriptPromise: Promise<void> | null = null;

function loadHCaptchaScript(): Promise<void> {
  if (typeof window !== 'undefined' && window.hcaptcha) {
    return Promise.resolve();
  }
  if (hcaptchaScriptPromise) {
    return hcaptchaScriptPromise;
  }
  hcaptchaScriptPromise = new Promise((resolve, reject) => {
    const script = document.createElement('script');
    script.src = 'https://js.hcaptcha.com/1/api.js?render=explicit';
    script.async = true;
    script.defer = true;
    script.onload = () => resolve();
    script.onerror = () => {
      hcaptchaScriptPromise = null;
      reject(new Error('Không thể tải script hCaptcha.'));
    };
    document.head.appendChild(script);
  });
  return hcaptchaScriptPromise;
}

export const HCaptchaWidget: React.FC<HCaptchaWidgetProps> = ({
  sitekey,
  rqdata,
  onVerify,
  onError,
}) => {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const widgetIdRef = useRef<string | number | null>(null);
  const onVerifyRef = useRef(onVerify);
  const onErrorRef = useRef(onError);
  onVerifyRef.current = onVerify;
  onErrorRef.current = onError;

  const [loading, setLoading] = useState(true);
  const [loadErr, setLoadErr] = useState<string | null>(null);

  useEffect(() => {
    let mounted = true;
    setLoading(true);
    setLoadErr(null);

    loadHCaptchaScript()
      .then(() => {
        if (!mounted || !containerRef.current || !window.hcaptcha) return;
        setLoading(false);
        containerRef.current.innerHTML = '';

        const widgetId = window.hcaptcha.render(containerRef.current, {
          sitekey,
          theme: 'dark',
          callback: (token: string) => {
            onVerifyRef.current(token);
          },
          'error-callback': () => {
            onErrorRef.current?.(
              'hCaptcha báo lỗi (có thể do sitekey Discord bị khóa theo domain discord.com).'
            );
          },
          'expired-callback': () => {
            onErrorRef.current?.('Captcha đã hết hạn, vui lòng xác minh lại.');
          },
        });
        widgetIdRef.current = widgetId;

        if (rqdata && window.hcaptcha.setData) {
          try {
            window.hcaptcha.setData(widgetId, { rqdata });
          } catch {
            // Ignore optional rqdata errors
          }
        }
      })
      .catch((err) => {
        if (!mounted) return;
        setLoading(false);
        const msg = err?.message || 'Không thể tải hCaptcha.';
        setLoadErr(msg);
        onErrorRef.current?.(msg);
      });

    return () => {
      mounted = false;
      if (widgetIdRef.current !== null && window.hcaptcha?.remove) {
        try {
          window.hcaptcha.remove(widgetIdRef.current);
        } catch {}
      }
      widgetIdRef.current = null;
    };
  }, [sitekey, rqdata]);

  return (
    <div className="flex flex-col items-center justify-center space-y-2">
      {loading && (
        <div className="flex items-center gap-2 text-xs text-slate-400 py-3">
          <Loader2 className="w-4 h-4 animate-spin text-indigo-400" />
          <span>Đang tải khung Captcha...</span>
        </div>
      )}
      {loadErr && (
        <div className="flex items-center gap-1.5 text-xs text-rose-300">
          <AlertCircle className="w-3.5 h-3.5 shrink-0" />
          <span>{loadErr}</span>
        </div>
      )}
      <div ref={containerRef} className="min-h-[78px] flex items-center justify-center" />
    </div>
  );
};
