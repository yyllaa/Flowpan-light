//
//
//
//

	export default {
		data() {
			return {
				hintLoading: false,
				hintLoadTimer: null,
			}
		},
		mounted() {
			window.CommonHeader.writeTopNav('photo', false, '#js_top_header_view');
			window.CommonHeader.setTopNavSelect('photo', false);
			this.$nextTick(() => {
				setTimeout(() => {
					$('[data-nav="photo"]').addClass('hover')
				}, 300);
				this.bindSearchBox();
			});
		},
		watch: {
			$route(to,from) {
				let $text = $('#js-top_search_text');
				let keyword = to.query.keyword,
				$clear = $('#js-top_search_clear');
				if(to.name == 'search') {
					$text.val(keyword);
					$clear.show();
				}
				else {
					$text.val('');
					$clear.hide();
				}
			}
		},
		methods: {
			bindSearchBox: function () {

				const that = this;
				let $text = $('#js-top_search_text'),
					$button = $('#js-top_search_button'),
					$suggest = $('#js-top_search_suggest'),
					$clear = $('#js-top_search_clear');
				let suggetHideTimer = null;
				function suggetHide() {
					suggetHideTimer && clearTimeout(suggetHideTimer);
					suggetHideTimer = setTimeout(() => {
						$suggest.hide()
					},100)
				}
				let Typing = false;
				$text.off().on('keyup', function(e) {
					let $this = $(this),
						txt = $.trim($this.val());
					function getHintCallback(data) {
						const aliasConfig = {
							//1 用户相册；2 人物；3 事物；4 地点；8 时间
							// '1': {
							// 	title: '我自己'
							// },
							'2': {
								title: '人物'
							},
							'3': {
								title: '事物'
							},
							'4': {
								title: '地点'
							},
							'8': {
								title: '时间'
							},
						};
						let arr = [];
						function formatItem(key,item) {
							function formatChild(child) {
								let _arr = [];
								for(var j in child) {
									_arr.push(`<li _album_id="${j}" _keyword="${child[j]}"><span>${child[j]}</span></li>`)
								}
								return _arr.join('');

							}
							return  `<div class="cell">
			                        <h3>${aliasConfig[key].title}</h3>
			                        <ul>${formatChild(item)}</ul>
                                </div>`
						}
						for(var i in data) {
							i != '1' && arr.push(formatItem(i,data[i]))
						}
						$suggest.html(arr.join(''));
						function bindEvent() {
							$suggest.find('[_album_id]').mousedown(function () {
								let albumId = $(this).attr('_album_id');
								let keyword = $(this).attr('_keyword');
								if(keyword) {
									that.$router.push({
										name:'search',
										query: {
											keyword,
											album_id:albumId
										}
									})
								}
							})
						}
						bindEvent()
					}
					if(txt.length) {
						$suggest.show();
						if(e.keyCode !== 13 && ! Typing) {
							that.hintLoadTimer && clearTimeout(that.hintLoadTimer);
							that.hintLoadTimer = setTimeout(function () {
								that.getSearchItem(txt,getHintCallback)
							},50);
						}
						$clear.show();
					}else {
						suggetHide();
						$clear.hide();
					}
				}).on('keydown', function(e) {
					if(e.keyCode === 13) {
						$button.trigger('click');
						return false;
					}
				}).blur((e) => {
					suggetHide()
				}).on('compositionend',function(){
					Typing = false;
				}).on('compositionstart',function(){
					Typing = true;
				})
				$clear.off().on('click', function () {
					$(this).hide();
					$text.val('');
					suggetHide();
					that.$router.push({
						name: 'index',
					})
					return false;
				});
				$button.off().on('click', function () {
					const _keyword = $text.val();
					const url = '//open.115.com/search/?keyword=' + _keyword;
					suggetHide();
					that.$router.push({
						name: 'search',
						query: {
							keyword: _keyword
						}
					})
					// location.href = '//115.com/?mode=search&submode=album&url='+ encodeURIComponent(url)
				});
			},
			getSearchItem(keyword,cb) {
				if(this.hintLoading) return false;
				this.hintLoading = true;
				this.$api({
					url: this.$con.photo.searchhint,
					params: {key_word:keyword}
				})
				.then(json => {
					cb && cb(json.data);
				})
				.catch(e=> {
					$.alertTip(e.message || e.error);
				})
				.finally(() => {
					this.hintLoading = false;
				})
			}
		}
	}
