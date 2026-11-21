/**
 * `@juzee/weave-asset-picker` 的入口。
 *
 * ⚠️ **默认不自动注册元素** —— 包被 import 时不该有副作用
 * （宿主要控制注册时机与标签名，比如一个页面挂两个不同基址的面板）。
 * IIFE 产物也一样：`window.WeaveAssetPicker.defineAssetPicker()` 显式调用。
 */
export {
  WeaveAssetPickerElement,
  defineAssetPicker,
  TAG_NAME,
  PICK_EVENT,
  PICK_MANY_EVENT,
  ERROR_EVENT,
} from './element.ts'
export { AssetApi, AssetApiError } from './api.ts'
export type { AssetApiOptions, FetchLike, UploadOptions } from './api.ts'
export {
  MESSAGES,
  ZH_MESSAGES,
  EN_MESSAGES,
  formatMessage,
  resolveMessages,
} from './i18n.ts'
export type { PickerLocale, PickerMessages, PickerMessagesOverrides } from './i18n.ts'
export type {
  Asset,
  AssetKind,
  AssetList,
  AssetState,
  ContractError,
  Derivative,
  ListQuery,
  PickedAsset,
} from './types.ts'