import React, { useState } from 'react';
import { Feather, Lock, ShieldCheck, Loader2 } from 'lucide-react';
import { useAppStore } from '../stores/appStore';

export const AuthGate: React.FC<{ children: React.ReactNode }> = ({
  children,
}) => {
  const authState = useAppStore((s) => s.authState);
  const authError = useAppStore((s) => s.authError);
  const login = useAppStore((s) => s.login);
  const setupInit = useAppStore((s) => s.setupInit);

  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [localError, setLocalError] = useState<string | null>(null);

  if (authState === 'authenticated') {
    return <>{children}</>;
  }

  if (authState === 'checking') {
    return (
      <div className="min-h-screen flex items-center justify-center bg-zinc-50 dark:bg-zinc-950 text-zinc-900 dark:text-zinc-100">
        <div className="flex flex-col items-center gap-3">
          <Loader2 className="w-6 h-6 animate-spin text-indigo-500" />
          <p className="text-sm text-zinc-500 dark:text-zinc-400">
            Connecting to Kestrel…
          </p>
        </div>
      </div>
    );
  }

  const isSetup = authState === 'setup';

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setLocalError(null);

    if (!password.trim()) {
      setLocalError('Password is required.');
      return;
    }

    if (isSetup && password !== confirm) {
      setLocalError('Passwords do not match.');
      return;
    }

    setSubmitting(true);
    try {
      if (isSetup) {
        await setupInit(password);
      } else {
        await login(password);
      }
      setPassword('');
      setConfirm('');
    } catch (err) {
      setLocalError(
        err instanceof Error ? err.message : 'Authentication failed',
      );
    } finally {
      setSubmitting(false);
    }
  };

  const errorText = localError || authError;

  return (
    <div className="min-h-screen flex items-center justify-center bg-zinc-50 dark:bg-zinc-950 px-4">
      <div className="w-full max-w-sm rounded-2xl border border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-900/90 p-7 shadow-xl">
        <div className="flex items-center gap-3 mb-6">
          <div className="w-10 h-10 rounded-xl bg-indigo-500/15 border border-indigo-500/30 flex items-center justify-center text-indigo-500">
            <Feather className="w-5 h-5" />
          </div>
          <div>
            <h1 className="text-lg font-semibold tracking-tight text-zinc-900 dark:text-zinc-100">
              Kestrel
            </h1>
            <p className="text-xs text-zinc-500 dark:text-zinc-400">
              Personal Agent OS
            </p>
          </div>
        </div>

        <h2 className="text-sm font-medium text-zinc-800 dark:text-zinc-200 mb-1 flex items-center gap-2">
          {isSetup ? (
            <>
              <ShieldCheck className="w-4 h-4 text-emerald-500" />
              First-Run Setup
            </>
          ) : (
            <>
              <Lock className="w-4 h-4 text-indigo-500" />
              Sign In
            </>
          )}
        </h2>
        <p className="text-xs text-zinc-500 dark:text-zinc-400 mb-5">
          {isSetup
            ? 'Set an owner password to secure your local Kestrel workbench.'
            : 'Enter your owner password to unlock Kestrel.'}
        </p>

        <form onSubmit={handleSubmit} className="space-y-3.5">
          <div>
            <label className="block text-xs font-medium text-zinc-600 dark:text-zinc-400 mb-1">
              Password
            </label>
            <input
              type="password"
              autoFocus
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              placeholder={isSetup ? 'Create a strong password' : '••••••••'}
              className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 px-3 py-2 text-sm text-zinc-900 dark:text-zinc-100 focus:outline-none focus:ring-2 focus:ring-indigo-500/50"
            />
          </div>

          {isSetup && (
            <div>
              <label className="block text-xs font-medium text-zinc-600 dark:text-zinc-400 mb-1">
                Confirm Password
              </label>
              <input
                type="password"
                value={confirm}
                onChange={(e) => setConfirm(e.target.value)}
                placeholder="Confirm password"
                className="w-full rounded-lg border border-zinc-300 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-950 px-3 py-2 text-sm text-zinc-900 dark:text-zinc-100 focus:outline-none focus:ring-2 focus:ring-indigo-500/50"
              />
            </div>
          )}

          {errorText && (
            <div className="rounded-lg bg-red-500/10 border border-red-500/25 px-3 py-2 text-xs text-red-600 dark:text-red-400">
              {errorText}
            </div>
          )}

          <button
            type="submit"
            disabled={submitting}
            className="w-full rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-white text-sm font-medium py-2 px-4 transition-colors flex items-center justify-center gap-2 cursor-pointer"
          >
            {submitting && <Loader2 className="w-4 h-4 animate-spin" />}
            {isSetup ? 'Initialize Kestrel' : 'Unlock Workbench'}
          </button>
        </form>
      </div>
    </div>
  );
};
