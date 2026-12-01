import { createContext, useContext, type ReactNode } from 'react';
import type { ApiClient } from './api';
import type { Page } from './copy';

export interface User {
  id: string;
  account: string;
  platform: boolean;
}

export interface Tenant {
  id: string;
  name: string;
  active: boolean;
  role?: string;
  summary?: any;
}

export interface FieldOption {
  value: string;
  label: string;
}

export interface FieldSpec {
  name: string;
  label: string;
  type?: string;
  options?: FieldOption[];
  multiple?: boolean;
  value?: string | number | boolean | string[];
  required?: boolean;
  min?: number;
  max?: number;
  help?: string;
  sensitive?: boolean;
}

export interface EditorConfig {
  title: string;
  fields: FieldSpec[];
  submit: (values: Record<string, any>, operation: string) => Promise<any>;
  intro?: ReactNode;
  saveWhenEmpty?: boolean;
}

export interface DetailAction {
  label: string;
  onClick: () => void | Promise<void>;
}

export interface SecretResult {
  key?: string;
  acceptance_token?: string;
}

export interface ConsoleContextValue {
  user: User;
  csrf: string;
  tenant: string;
  tenants: Tenant[];
  page: Page;
  filters: Record<string, string>;
  pageNumber: number;
  api: ApiClient;
  collection: (path: string) => Promise<any[]>;
  scoped: (path: string) => string;
  tenantPath: (resource: string) => string;
  navigate: (page: Page) => void;
  notice: (text: ReactNode) => void;
  edit: (config: EditorConfig) => void;
  detail: (title: string, content: ReactNode, actions?: DetailAction[]) => void;
  closeDetail: () => void;
  secret: (result: SecretResult) => void;
  role: () => string | undefined;
  syncTenants: () => Promise<void>;
  reloadPage: () => void;
  reloadPageAndWait: () => Promise<boolean>;
  settlePage: (success: boolean) => void;
  readbackPending: boolean;
  setFilters: (filters: Record<string, string>) => void;
  setPageNumber: (page: number) => void;
  logout: () => Promise<void>;
  openCallTest: (alias: string) => Promise<void>;
  // One-time secret handoff (API key / model alias) stays inside the shell and
  // surfaces only through consumeHandoff at the playground mount; it is never
  // broadcast on the context value every feature can read.
  consumeHandoff: () => { key?: string; model?: string } | null;
  setPageAction: (action: { label: string; onClick: () => void | Promise<void> } | null) => void;
  selectTenant: (id: string) => void;
}

export const ConsoleContext = createContext<ConsoleContextValue | null>(null);

export function useConsole(): ConsoleContextValue {
  const value = useContext(ConsoleContext);
  if (!value) throw new Error('console context unavailable');
  return value;
}
