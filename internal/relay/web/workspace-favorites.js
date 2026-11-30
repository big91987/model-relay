// 模型收藏功能模块：收藏集合读取、收藏 / 取消收藏、仅看收藏过滤与空态恢复。
// favoritesOnly 是本模块自有的交互状态，不进入工作台全局 state；会话结束时由工作台经 reset() 清理。
// 业务中立原语（node / button / api / collection / scoped / notice）由工作台在装配时经
// createWorkspaceFavorites 显式参数注入，本模块不读取全局作用域，依赖清单即参数列表；
// 模型页只通过返回的窄接口接入，不反向持有模块内部状态。
function createWorkspaceFavorites({node, button, api, collection, scoped, notice}) {
  let favoritesOnly = false;
  const active = () => favoritesOnly;
  function reset() { favoritesOnly = false; }
  async function load(platform) {
    return new Set(await collection(scoped(platform ? 'model-favorites?include_ungranted=true' : 'model-favorites')));
  }
  function filter(values, favorites) { return favoritesOnly ? values.filter(row => favorites.has(row.alias)) : values; }
  function toggle(row, favorites, rerender) {
    const favorite = button(favorites.has(row.alias) ? '已收藏' : '收藏', async () => {
      if (favorite.disabled) return;
      favorite.disabled = true;
      const favorited = favorites.has(row.alias);
      try {
        await api(scoped('model-favorites/' + encodeURIComponent(row.alias)), favorited ? 'DELETE' : 'PUT');
        if (favorited) favorites.delete(row.alias); else favorites.add(row.alias);
        favorite.textContent = favorited ? '收藏' : '已收藏';
        favorite.setAttribute('aria-pressed', favorited ? 'false' : 'true');
        if (favoritesOnly && favorited) await rerender();
      } catch (error) { if (error.name === 'AbortError') throw error; notice('收藏保存失败：' + error.message + '；显示状态未变，请重试。'); }
      finally { favorite.disabled = false; }
    });
    favorite.setAttribute('aria-pressed', favorites.has(row.alias) ? 'true' : 'false');
    favorite.className = 'favorite-toggle';
    return favorite;
  }
  function toolbar(rerender) {
    const onlyFavorites = button(favoritesOnly ? '仅看收藏：开' : '仅看收藏', async () => { favoritesOnly = !favoritesOnly; await rerender(); });
    onlyFavorites.setAttribute('aria-pressed', favoritesOnly ? 'true' : 'false');
    const bar = node('div', '', 'toolbar'); bar.append(onlyFavorites);
    return bar;
  }
  function empty(rerender) {
    const back = node('div', '', 'toolbar'); back.append(button('查看全部模型', async () => { favoritesOnly = false; await rerender(); }));
    return [node('div', '暂无收藏模型；在模型行点「收藏」后会出现在这里。', 'empty'), back];
  }
  return { active, reset, load, filter, toggle, toolbar, empty };
}
