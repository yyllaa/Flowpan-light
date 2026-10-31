//
//
//
//

export default {
	name: "searchNav",
	mounted() {
		window.CommonHeader.writeSeachSide('open', location.href, '#js_search_nav');
		this.bindSearch();
	},
	methods: {
		bindSearch() {
			let that = this;
			let $back = $('#js-search_back');
			$back.off('click').on('click',function () {
				that.$router.push({
					name: 'index',
				})
			});
		}
	}
}
