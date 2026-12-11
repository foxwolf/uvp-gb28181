import type { Method, AxiosError, AxiosResponse, AxiosRequestConfig } from "axios";

export type resultType = {
  accessToken?: string;
};

export type RequestMethods = Extract<Method, "get" | "post" | "put" | "delete" | "patch" | "option" | "head">;

export interface HttpError extends AxiosError {
  isCancelRequest?: boolean;
}

export interface HttpResponse extends AxiosResponse {
  config: HttpRequestConfig;
}

export interface HttpRequestConfig extends AxiosRequestConfig {
  beforeRequestCallback?: (request: HttpRequestConfig) => void;
  beforeResponseCallback?: (response: HttpResponse) => void;
  showErrorMessage?: boolean;
  /** 请求携带凭据时，失败日志只记录状态，避免输出 Axios 中的请求体。 */
  sensitive?: boolean;
}

export default class Http {
  request<T>(method: RequestMethods, url: string, param?: AxiosRequestConfig, axiosConfig?: HttpRequestConfig): Promise<T>;
  post<T, P>(url: string, params?: P, config?: HttpRequestConfig): Promise<T>;
  get<T, P>(url: string, params?: P, config?: HttpRequestConfig): Promise<T>;
}
